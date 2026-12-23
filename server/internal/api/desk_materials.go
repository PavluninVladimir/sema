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
	"golang.org/x/net/html"
)

// Храним только текст, проверяемые адреса и дескрипторы. Файлы запрашиваем по нажатию.
type meetingMaterial struct {
	notes string
	links []string
	files []mail.DeskPart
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
func meetingAnchors(body string) []string {
	var links []string
	tok := html.NewTokenizer(strings.NewReader(body))
	for len(links) < 32 {
		kind := tok.Next()
		if kind == html.ErrorToken {
			break
		}
		if kind != html.StartTagToken && kind != html.SelfClosingTagToken {
			continue
		}
		tag := tok.Token()
		if tag.Data != "a" {
			continue
		}
		for _, a := range tag.Attr {
			if a.Key == "href" {
				if _, ok := meetingWebURL(a.Val); ok {
					links = append(links, a.Val)
				}
				break
			}
		}
	}
	return links
}

func addMeetingLinks(doc *Document, place, notes string, anchors []string) {
	seen := map[string]bool{}
	add := func(raw string, join bool) {
		if len(seen) >= 32 || seen[raw] {
			return
		}
		u, ok := meetingWebURL(raw)
		if !ok {
			return
		}
		seen[raw] = true
		label := "Открыть ссылку"
		if join {
			label = "Подключиться"
		}
		doc.Components = append(doc.Components, Component{Type: "row", Subtitle: meetingLinkLabel(u), Actions: []Action{{Action: "$open", Label: label, Target: raw}}})
	}
	for _, raw := range meetingURL.FindAllString(place, 8) {
		add(trimWebAddress(raw), true)
	}
	for _, raw := range anchors {
		add(raw, false)
	}
	for _, raw := range meetingURL.FindAllString(notes, 32) {
		add(trimWebAddress(raw), false)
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
func (s *Server) meetingMaterials(doc *Document, event calendar.Event) {
	key, ok := s.meetingMaterialKey(event)
	if !ok {
		addMeetingLinks(doc, event.Place, "", nil)
		return
	}
	result := s.deskData.materials.get(key, func() ([]meetingMaterial, string) {
		body, files, err := s.eng.DeskMeetingBody(event)
		if err != nil {
			return nil, "Не удалось получить описание и файлы встречи из Exchange."
		}
		m := meetingMaterial{notes: body.Text}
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
	if result.problem != "" {
		doc.Components = append(doc.Components, Component{Type: "row", Caption: result.problem})
	} else if result.loading && len(result.items) == 0 {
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
		files, err := s.eng.DeskExchangeFiles(key.name, []string{f.ID}, mail.MaxOutgoingBytes)
		data, found := files[f.ID]
		return f.Name, data, err == nil && found
	}
	return "", nil, false
}
func (s *Server) handleMeetingFile(w http.ResponseWriter, r *http.Request) {
	if s.auth.Identify(r).Kind != "desk" {
		http.Error(w, "Только в приложении Desk", http.StatusForbidden)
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
