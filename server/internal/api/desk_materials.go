package api

import (
	"fmt"
	"golang.org/x/text/encoding/charmap"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/mail"
	"github.com/PavluninVladimir/sema/server/internal/mail/ews"
	"golang.org/x/net/html"
)

// В кеше открытой встречи храним участников, текст, ссылки и дескрипторы. Файлы запрашиваем по нажатию.
type meetingMaterial struct {
	proposalIssue string
	guests        []ews.MeetingGuest
	notes         string
	links         []meetingAnchor
	files         []mail.DeskPart
}

var meetingURL = regexp.MustCompile(`(?i)https?://[^\s<>"«»]+`)

func meetingWebURL(raw string) (*url.URL, bool) {
	if len(raw) > 8192 || strings.Contains(raw, "\\") || strings.IndexFunc(raw, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) || unicode.Is(unicode.Cf, r) }) >= 0 {
		return nil, false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Opaque != "" || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, false
	}
	return u, true
}
func compactMeetingPlace(place string) string {
	return meetingURL.ReplaceAllStringFunc(place, func(raw string) string {
		if u, ok := meetingWebURL(trimWebAddress(raw)); ok {
			return u.Host
		}
		return "Ссылка недоступна"
	})
}
func trimWebAddress(s string) string {
	s = strings.TrimRight(s, ".,;!…")
	for _, pair := range [][2]string{{"(", ")"}, {"[", "]"}} {
		for strings.HasSuffix(s, pair[1]) && strings.Count(s, pair[1]) > strings.Count(s, pair[0]) {
			s = strings.TrimSuffix(s, pair[1])
		}
	}
	return s
}

type meetingAnchor struct{ address, title string }

func meetingAnchors(body string) []meetingAnchor {
	var links []meetingAnchor
	tok := html.NewTokenizer(strings.NewReader(body))
	var address string
	var title strings.Builder
	finish := func() {
		if address == "" {
			return
		}
		label := strings.Join(strings.Fields(repairMeetingText(title.String())), " ")
		if strings.Contains(label, "?") && strings.Contains(label, "=") || meetingURL.MatchString(label) || strings.Contains(label, "://") || strings.IndexFunc(label, func(r rune) bool { return unicode.Is(unicode.Cf, r) }) >= 0 {
			label = ""
		}
		if chars := []rune(label); len(chars) > 96 {
			label = string(chars[:95]) + "…"
		}
		links = append(links, meetingAnchor{address, label})
		address = ""
		title.Reset()
	}
	for len(links) < 32 {
		switch tok.Next() {
		case html.ErrorToken:
			finish()
			return links
		case html.StartTagToken, html.SelfClosingTagToken:
			tag := tok.Token()
			if tag.Data == "br" && address != "" {
				title.WriteByte(' ')
			}
			if tag.Data != "a" {
				continue
			}
			finish()
			for _, a := range tag.Attr {
				if a.Key == "href" {
					if _, ok := meetingWebURL(a.Val); ok && len(links) < 32 {
						address = a.Val
					}
					break
				}
			}
		case html.EndTagToken:
			if tag, _ := tok.TagName(); string(tag) == "a" {
				finish()
			}
		case html.TextToken:
			if address != "" && title.Len() < 512 {
				t := tok.Text()
				title.Write(t[:min(len(t), 512-title.Len())])
			}
		}
	}
	return links
}

func meetingLinkGroup(u *url.URL, place bool) string {
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	matches := func(domain string) bool { return host == domain || strings.HasSuffix(host, "."+domain) }
	if place || matches("meet.google.com") || matches("teams.microsoft.com") || matches("teams.live.com") ||
		matches("zoom.us") || matches("webex.com") || matches("mts-link.ru") || matches("telemost.yandex.ru") ||
		strings.HasPrefix(host, "meet.") || strings.HasPrefix(host, "conference.") {
		return "meeting-join"
	}
	if matches("vk.com") || matches("t.me") || matches("youtube.com") || matches("linkedin.com") || matches("ok.ru") ||
		matches("instagram.com") || matches("facebook.com") || matches("rutube.ru") {
		return "meeting-extra"
	}
	return "meeting-material"
}

func addMeetingLinks(doc *Document, place, notes string, anchors []meetingAnchor) {
	// Название даёт письмо, адрес и узел назначения берём только из проверенной ссылки.
	titles := map[string]string{}
	for _, a := range anchors {
		if titles[a.address] == "" {
			titles[a.address] = a.title
		}
	}
	seen := map[string]bool{}
	groups := map[string][]Component{}
	add := func(raw string, place bool) {
		if len(seen) >= 32 || seen[raw] {
			return
		}
		u, ok := meetingWebURL(raw)
		if !ok {
			return
		}
		seen[raw] = true
		group := meetingLinkGroup(u, place)
		label := "Открыть ссылку"
		if group == "meeting-join" {
			label = "Подключиться"
		}
		groups[group] = append(groups[group], Component{Type: "row", Style: group, Title: titles[raw], Subtitle: meetingLinkLabel(u), Actions: []Action{{Action: "$open", Label: label, Target: raw}}})
	}
	for _, raw := range meetingURL.FindAllString(place, 8) {
		add(trimWebAddress(raw), true)
	}
	for _, a := range anchors {
		add(a.address, false)
	}
	for _, raw := range meetingURL.FindAllString(notes, 32) {
		add(trimWebAddress(raw), false)
	}
	for _, group := range []string{"meeting-join", "meeting-material", "meeting-extra"} {
		doc.Components = append(doc.Components, groups[group]...)
	}
}

func (s *Server) meetingMaterialKey(e calendar.Event) (deskSourceKey, bool) {
	name, ok := strings.CutPrefix(e.Calendar, "ews:")
	conf := s.eng.DeskMailConfigs()[name]
	if !ok || conf == nil || e.RemoteID == "" {
		return deskSourceKey{}, false
	}
	k := deskMailboxKey(name, conf)
	k.auth += ":" + meetingStamp(e)
	k.interval = 5 * time.Minute
	return k, true
}

// Only the selected document carries the roster. Do not copy it to every grid cell.
func meetingRoster(guests []ews.MeetingGuest, user string, event calendar.Event) []Component {
	seen := map[string]bool{}
	var rows []Component
	for _, g := range guests {
		addr := strings.ToLower(g.Address)
		if addr != "" && seen[addr] {
			continue
		}
		seen[addr] = true
		label := g.Name
		if label == "" {
			label = g.Address
		}
		if label == "" {
			label = "Участник без имени"
		}
		role := ""
		if (addr != "" && strings.EqualFold(addr, user)) || (g.Response == "Organizer" && event.ExchangeOrganizer) {
			role = "self"
			if g.Response != "Organizer" && event.InviteStatus != "" {
				g.Response = event.InviteStatus
			}
		}
		rows = append(rows, Component{Type: "row", Title: label, Subtitle: g.Address, Role: role, Tint: g.Response})
	}
	return rows
}

func (s *Server) meetingMaterials(doc *Document, event calendar.Event) {
	key, ok := s.meetingMaterialKey(event)
	if !ok {
		addMeetingLinks(doc, event.Place, "", nil)
		return
	}
	result := s.deskData.materials.get(key, func() ([]meetingMaterial, string) {
		body, files, err := s.meetingContent(event)
		if err != nil {
			return nil, "Не удалось получить описание и файлы встречи из Exchange."
		}
		m := meetingMaterial{notes: body.Text, guests: body.Guests, proposalIssue: body.ProposalIssue}
		if strings.EqualFold(body.Type, "HTML") {
			m.notes = mail.TextFromHTML(body.Text)
			m.links = meetingAnchors(body.Text)
		}
		m.notes = repairMeetingText(m.notes)
		if len(m.notes) > 65536 {
			m.notes = strings.ToValidUTF8(m.notes[:65536], "") + "…"
		}
		for _, file := range files {
			if file.ID.ID == "" || file.Inline || file.Size < 0 {
				continue
			}
			name := strings.TrimSpace(file.Name)
			if name == "" {
				name = "Вложение"
			}
			m.files = append(m.files, mail.DeskPart{ID: file.ID.ID, Name: name, Size: file.Size})
		}
		return []meetingMaterial{m}, ""
	})
	var m meetingMaterial
	if len(result.items) > 0 {
		m = result.items[0]
	}
	addMeetingLinks(doc, event.Place, m.notes, m.links)
	if invitationStatus(event) && m.proposalIssue != "" {
		doc.Components = append(doc.Components, Component{Type: "row", Style: "meeting-proposal-unavailable", Caption: m.proposalIssue})
	}
	if len(m.guests) > 0 {
		user := strings.TrimPrefix(event.Calendar, "ews:")
		if ews.SMTPAddress(key.login) {
			user = key.login
		}
		doc.Components = append(doc.Components, Component{Type: "section", Style: "meeting-guests", Title: "Участники", Children: meetingRoster(m.guests, user, event)})
	}
	if result.problem != "" && !result.loading {
		// A new explicit opening can retry a failed lookup. Keep successful
		// entries (including attachment descriptors) and in-flight loads intact.
		cache := &s.deskData.materials
		cache.mu.Lock()
		if entry := cache.entries[key]; entry != nil && !entry.loading && entry.attempt == result.attempt && entry.problem != "" {
			entry.attempt = time.Time{}
		}
		cache.mu.Unlock()
		doc.Components = append(doc.Components, Component{Type: "row", Style: "meeting-error", Caption: result.problem})
	} else if result.loading && (len(result.items) == 0 || result.problem != "") {
		doc.Components = append(doc.Components, Component{Type: "row", Style: "meeting-loading", Caption: "Загружаем описание и вложения…"})
	}
	if len(m.files) > 0 {
		section := Component{Type: "section", ID: "mail-parts-meeting-" + event.ID, Style: "mail-parts", Title: "Файлы встречи", Expanded: true}
		for _, f := range m.files {
			if f.Size > mail.MaxOutgoingBytes {
				doc.Components = append(doc.Components, Component{Type: "row", Subtitle: f.Name, Caption: "Файл больше 20 МиБ. Откройте его в Exchange."})
				continue
			}
			path := fmt.Sprintf("/api/meeting-file/%s/%s", event.ID, meetingFileKey(key, event, f))
			section.Children = append(section.Children, Component{Type: "row", Subtitle: f.Name, Caption: humanBytes(f.Size), Actions: []Action{{Action: "$open", Target: path, Label: "Открыть"}}})
		}
		if len(section.Children) > 0 {
			doc.Components = append(doc.Components, section)
		}
	}
	if notes := strings.TrimSpace(compactMeetingPlace(m.notes)); notes != "" {
		doc.Components = append(doc.Components, Component{Type: "row", Title: "Описание", Text: notes})
	}
}
func meetingFileKey(k deskSourceKey, e calendar.Event, f mail.DeskPart) string {
	return fileToken(fmt.Sprintf("%x/%s/%s", k.connection, meetingStamp(e), f.ID))
}
func (s *Server) meetingFile(id, token string) (string, []byte, bool) {
	event, loaded := s.cachedAppointment(id)
	if loaded.IsZero() {
		return "", nil, false
	}
	key, ok := s.meetingMaterialKey(event)
	if !ok {
		return "", nil, false
	}
	cached := s.deskData.materials.get(key, nil)
	if len(cached.items) != 1 || time.Since(cached.loaded) > key.interval || cached.problem != "" {
		return "", nil, false
	}
	for _, f := range cached.items[0].files {
		if f.Size > mail.MaxOutgoingBytes || meetingFileKey(key, event, f) != token {
			continue
		}
		if cfg := s.eng.DeskMailConfig(key.name); cfg != nil {
			var b []byte
			if !s.eng.Store().DeskObject(key.name, meetingObject(deskMailboxKey(key.name, cfg), event, f.ID), &b).IsZero() {
				return f.Name, b, true
			}
		}
		files, err := s.eng.DeskMeetingFiles(key.name, []string{f.ID}, mail.MaxOutgoingBytes)
		data, found := files[f.ID]
		return f.Name, data, err == nil && found
	}
	return "", nil, false
}
func (s *Server) handleMeetingFile(w http.ResponseWriter, r *http.Request) {
	if s.auth.Identify(r).Kind != "desk" {
		http.Error(w, "Только в приложении на Mac", http.StatusForbidden)
		return
	}
	name, data, ok := s.meetingFile(r.PathValue("id"), r.PathValue("file"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	writeClientAttachment(w, name, data)
}

// Repair only reversible runs with the characteristic KOI8-R rendering
// of UTF-8 Cyrillic. Preserve valid text, URLs and punctuation verbatim.
func repairMeetingText(text string) string {
	// A single damaged letter is ambiguous by itself. Recover short words only
	// alongside a longer, reversible run on the same line.
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if repaired := repairMeetingLine(line, 2); repaired != line {
			lines[i] = repairMeetingLine(line, 1)
		}
	}
	return strings.Join(lines, "\n")
}
func repairMeetingLine(text string, minimum int) string {
	var out strings.Builder
	start := 0
	for i := 0; i < len(text); {
		r, n := utf8.DecodeRuneInString(text[i:])
		if r != 'п' && r != 'я' {
			i += n
			continue
		}
		j := i
		graphic := false
		for j < len(text) {
			lead, width := utf8.DecodeRuneInString(text[j:])
			if (lead != 'п' && lead != 'я') || j+width >= len(text) {
				break
			}
			tail, w := utf8.DecodeRuneInString(text[j+width:])
			b, valid := charmap.KOI8R.EncodeRune(tail)
			if !valid || b < 0x80 || b > 0xbf {
				break
			}
			graphic = graphic || tail >= 0x2500 && tail <= 0x25ff
			j += width + w
		}
		if j == i {
			i += n
			continue
		}
		if graphic {
			raw, err := charmap.KOI8R.NewEncoder().String(text[i:j])
			if err == nil && utf8.ValidString(raw) && utf8.RuneCountInString(raw) >= minimum && strings.IndexFunc(raw, func(r rune) bool { return !unicode.Is(unicode.Cyrillic, r) }) < 0 {
				out.WriteString(text[start:i])
				out.WriteString(raw)
				start = j
			}
		}
		i = j
	}
	if start == 0 {
		return text
	}
	out.WriteString(text[start:])
	return out.String()
}

func meetingLinkLabel(u *url.URL) string {
	// Do not display query strings, fragments or long invitation tokens.
	var parts []string
	for _, part := range strings.Split(u.EscapedPath(), "/") {
		if part == "" {
			continue
		}
		if len(part) > 30 || len(parts) >= 3 {
			parts = append(parts, "…")
			break
		}
		parts = append(parts, part)
	}
	if len(parts) == 0 {
		return u.Host
	}
	return u.Host + "/" + strings.Join(parts, "/")
}
