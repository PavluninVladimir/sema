package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/mail"
	"github.com/PavluninVladimir/sema/server/internal/mail/ews"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

type deskQuestion struct {
	Op, Account, Query, Screen, Day string
	Thread                          []string
	Fields                          map[string]string
	Files                           bool
	Events                          []deskCitation
}
type deskCitation struct {
	Slots  string `json:"slots,omitempty"`
	Title  string `json:"title"`
	Detail string `json:"detail,omitempty"`
	Target string `json:"target,omitempty"`
	Email  string `json:"email,omitempty"`
}
type deskAnswer struct {
	Photo    string         `json:"photo,omitempty"`
	Contact  *ews.Contact   `json:"contact,omitempty"`
	Text     string         `json:"text,omitempty"`
	Status   string         `json:"status,omitempty"`
	Sources  []deskCitation `json:"sources,omitempty"`
	Accounts []string       `json:"accounts,omitempty"`
}

func (s *Server) handleDeskAssist(w http.ResponseWriter, r *http.Request) {
	if s.auth.Identify(r).Kind != "desk" {
		http.Error(w, "Только в приложении на Mac", http.StatusForbidden)
		return
	}
	var q deskQuestion
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&q); err != nil || len(q.Query) > 1024 || len(q.Events) > 100 || len(q.Thread) > 12 {
		http.Error(w, "Проверьте размер запроса", 400)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 50*time.Second)
	defer cancel()
	deskOperation(r, q.Op)
	a := s.deskAssist(ctx, q)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(a)
}

func deskInterval(f map[string]string) (time.Time, time.Time, error) {
	z, err := time.LoadLocation(f["zone"])
	if err != nil || f["zone"] == "" {
		return time.Time{}, time.Time{}, fmt.Errorf("Укажите часовой пояс встречи.")
	}
	parse := func(side string) (time.Time, error) {
		value := f[side+"_date"] + " " + f[side+"_time"]
		if f["all_day"] == "true" {
			value = f[side+"_date"] + " 00:00"
		}
		const layout = "2006-01-02 15:04"
		t, err := time.ParseInLocation(layout, value, z)
		if err != nil || t.Format(layout) != value {
			return time.Time{}, fmt.Errorf("Проверьте дату и время встречи.")
		}
		return t, nil
	}
	from, err := parse("start")
	if err != nil {
		return from, from, err
	}
	to, err := parse("end")
	if err != nil {
		return from, to, err
	}
	if f["all_day"] == "true" {
		to = to.AddDate(0, 0, 1)
	}
	if !to.After(from) || to.Sub(from) > 31*24*time.Hour {
		return from, to, fmt.Errorf("Проверьте интервал встречи (до 31 дня).")
	}
	return from, to, nil
}
func deskExcerpt(v string, n int) string {
	v = strings.TrimSpace(v)
	if len(v) <= n {
		return v
	}
	runes := []rune(v)
	if len(runes) <= n {
		return v
	}
	return string(runes[:n]) + "…"
}
func (s *Server) deskAssist(ctx context.Context, q deskQuestion) (a deskAnswer) {
	boxes := s.eng.DeskMailConfigs()
	q.Query = strings.TrimSpace(q.Query)
	switch q.Op {
	case "sender_photo", "sender_contact":
		return s.senderInfo(ctx, q, boxes)
	case "accounts", "exchange":
		for k, c := range boxes {
			if c != nil && (q.Op == "accounts" || c.Auth == store.AuthEWS) {
				a.Accounts = append(a.Accounts, k)
			}
		}
		slices.Sort(a.Accounts)
		preferred := q.Account
		if part, code, ok := strings.Cut(strings.TrimPrefix(q.Screen, mailClientScreen), "~"); ok && (part == "folder" || part == "letter") {
			if pos, err := parseClientPosition(code, part == "letter"); err == nil {
				preferred = pos.Account
			}
		}
		if i := slices.Index(a.Accounts, preferred); i > 0 {
			copy(a.Accounts[1:i+1], a.Accounts[:i])
			a.Accounts[0] = preferred
		}
		if len(a.Accounts) == 0 {
			a.Status = "Нет подключённых ящиков."
			if q.Op == "exchange" {
				a.Status = "Подключите ящик Exchange в настройках почты."
			}
		}
		return
	case "schedule":
		return s.deskSchedule(ctx, q, boxes)
	case "people", "availability":
		if q.Op == "people" && q.Account == "" && q.Screen == "calendar-event" {
			a = s.deskAssist(ctx, deskQuestion{Op: "exchange"})
			if len(a.Accounts) != 1 {
				if len(a.Accounts) > 1 {
					a.Status = "Выберите справочник Exchange"
				}
				return
			}
			q.Account = a.Accounts[0]
		}
		if c := boxes[q.Account]; c == nil || c.Auth != store.AuthEWS {
			a.Status = "Выберите подключение Exchange."
			return
		}
		if q.Op == "people" {
			if len([]rune(q.Query)) < 2 {
				a.Status = "Введите хотя бы две буквы фамилии или адреса."
				return
			}
			ctx, cancel := context.WithTimeout(ctx, 7*time.Second)
			defer cancel()
			people, err := s.eng.DeskPeople(ctx, q.Account, q.Query)
			if err != nil {
				a.Status = "Справочник Exchange недоступен. Повторите поиск позже."
				return
			}
			for _, p := range people {
				a.Sources = append(a.Sources, deskCitation{Title: p.Name, Email: p.Email})
			}
			if len(people) == 0 {
				a.Status = "Совпадений нет. Уточните фамилию или адрес."
			}
			return
		}
		from, to, err := deskInterval(q.Fields)
		if err != nil {
			a.Status = err.Error()
			return
		}
		addrs, err := mail.ParseRecipients(q.Fields["attendees"])
		if err != nil || len(addrs) == 0 || len(addrs) > ews.MaxCalendars {
			a.Status = "Укажите от 1 до 100 адресов участников."
			return
		}
		states, err := s.eng.DeskAvailability(ctx, q.Account, addrs, from, to)
		if err != nil || len(states) != len(addrs) {
			a.Status = "Нет данных о занятости. Проверьте подключение и доступ к календарям."
			return
		}
		a.Status = from.Format("02.01 15:04") + " – " + to.Format("02.01 15:04") + " · " + q.Fields["zone"]
		for i, email := range addrs {
			a.Sources = append(a.Sources, deskCitation{Title: email, Detail: states[i]})
		}
		return
	case "search":
		if q.Query == "" || boxes[q.Account] == nil {
			a.Status = "Выберите ящик и введите запрос."
			return
		}
		hits, semantic, err := s.eng.DeskSearch(ctx, q.Account, q.Query)
		if err != nil {
			a.Status = "Поиск сейчас недоступен."
			return
		}
		a.Status = "По смыслу и словам"
		if !semantic {
			a.Status = "По словам · локальные эмбеддинги недоступны"
		}
		for _, hit := range hits {
			if hit.Scope != q.Account || hit.Source != "mail" {
				continue
			}
			row := deskCitation{Title: deskExcerpt(hit.Title, 140), Detail: deskExcerpt(hit.Body, 160)}
			if m, err := s.eng.Store().MailboxMessage(q.Account, hit.Ref); err == nil && m != nil {
				row.Target = "msg:" + strconv.FormatInt(m.ID, 10)
			} else {
				row.Target = s.cachedDeskTarget(q.Account, hit.Ref, boxes[q.Account])
			}
			a.Sources = append(a.Sources, row)
		}
		if len(a.Sources) == 0 {
			a.Status += " · ничего не найдено"
		}
		return
	}
	var instruction, data string
	switch q.Op {
	case "wiki_document", "wiki_diagram", "wiki_diagram_edit", "wiki_compare", "wiki_shorten", "wiki_clarify":
		instruction, data, a.Status = wikiAdvice(q)
		if a.Status != "" {
			return
		}
	case "check", "draft":
		f := q.Fields
		if q.Op == "check" {
			instruction = "Проверь черновик. Укажи только существенные ошибки, неясные сроки и недостающие действия. До четырёх коротких пунктов."
			var warnings []string
			if to, err := mail.ParseRecipients(f["to"]); err != nil || len(to) == 0 {
				warnings = append(warnings, "Проверьте получателя.")
			}
			if strings.TrimSpace(f["subject"]) == "" {
				warnings = append(warnings, "Не указана тема.")
			}
			low := strings.ToLower(f["body"])
			if !q.Files && (strings.Contains(low, "вложен") || strings.Contains(low, "прикреп") || strings.Contains(low, "прилага")) {
				warnings = append(warnings, "Упомянуто вложение, но файл не добавлен.")
			}
			a.Text = strings.Join(warnings, "\n")
		} else {
			instruction = "По заметкам составь короткий деловой черновик письма. Верни только текст, без подписи."
			if strings.TrimSpace(q.Query+f["subject"]+f["body"]) == "" {
				a.Status = "Введите тему, текст или пожелания к письму."
				return
			}
		}
		data = "Тема: " + deskExcerpt(f["subject"], 300) + "\nЧерновик: " + deskExcerpt(f["body"], 9000) + "\nПожелания: " + q.Query
	case "plan":
		if _, err := time.Parse(time.DateOnly, q.Day); err != nil {
			a.Status = "Выберите дату."
			return
		}
		instruction = "Составь короткий план дня по времени. Назови пересечения. Не считай отсутствие событий доказательством доступности. Сошлись на номерах встреч [1], [2]."
		data = "Дата: " + q.Day
		for _, ev := range q.Events {
			if !strings.HasPrefix(ev.Target, "calendar:event~") {
				continue
			}
			ev.Title = deskExcerpt(ev.Title, 160)
			ev.Detail = deskExcerpt(ev.Detail, 80)
			ev.Email = ""
			a.Sources = append(a.Sources, ev)
			data += fmt.Sprintf("\n[%d] %s %s", len(a.Sources), ev.Detail, ev.Title)
			if len(a.Sources) == 40 {
				a.Status = "Первые 40 событий дня."
				break
			}
		}
		if len(a.Sources) == 0 {
			a.Status = "В выбранных календарях на этот день нет загруженных встреч."
			return
		}
	case "summary", "reply":
		instruction = "Кратко изложи суть переписки, решения, сроки и открытые вопросы. Приводи номера источников [1], [2] из списка. Не дополняй отсутствующие части."
		if q.Op == "reply" {
			instruction = "Предложи два разных коротких варианта ответа на письмо [1]. Не обещай действий от имени автора. Отдели варианты пустой строкой."
		}
		var ok bool
		a.Sources, data, ok = s.assistThread(q, boxes)
		if !ok {
			a.Status = "Откройте письмо заново, чтобы прочитать его содержимое."
			return
		}
	default:
		a.Status = "Операция недоступна."
		return
	}
	answer, err := s.eng.DeskSuggestion(ctx, instruction, data)
	if err != nil {
		a.Status = err.Error()
		return
	}
	if q.Op == "wiki_shorten" || q.Op == "wiki_clarify" {
		if len([]rune(answer)) > 16000 {
			a.Status = "Ответ слишком длинный. Выделите меньший фрагмент."
			return
		}
		a.Text = strings.TrimSpace(answer)
		return
	}
	a.Text = strings.TrimSpace(a.Text + "\n" + deskExcerpt(answer, 3500))
	return
}

func (s *Server) cachedDeskTarget(account, ref string, cfg *store.MailConf) string {
	k := deskMailboxKey(account, cfg)
	cache := &s.deskData.mail
	cache.mu.Lock()
	defer cache.mu.Unlock()
	for key, row := range cache.items {
		if key.source != k || key.uid != 0 || cfg.Skipped(key.folder) {
			continue
		}
		for _, it := range row.value.entries {
			if strings.Trim(it.MessageID, " <>") == ref {
				return mailClientScreen + "letter~" + clientPosition(engine.MailPosition{Account: account, Folder: key.folder, Validity: row.value.validity, UID: it.UID})
			}
		}
	}
	return ""
}

// Reading a thread never fetches other letters. Only actual, available bodies
// with shared Message-ID references from one account can enter a prompt.
func (s *Server) assistLetter(screen string, boxes map[string]*store.MailConf) (*store.Message, string) {
	if code, ok := strings.CutPrefix(screen, mailClientScreen+"letter~"); ok {
		pos, err := parseClientPosition(code, true)
		cfg := boxes[pos.Account]
		if err != nil || cfg == nil || cfg.Skipped(pos.Folder) {
			return nil, ""
		}
		key := deskMailKey{deskMailboxKey(pos.Account, cfg), pos.Folder, pos.Validity, pos.UID, 0, 0}
		cache := &s.deskData.mail
		cache.mu.Lock()
		row := cache.items[key]
		var m mail.FolderMessage
		if row != nil {
			m = row.value.letter
		}
		cache.mu.Unlock()
		if m.UID == 0 {
			return nil, ""
		}
		refs := strings.Join(m.Refs, " ") + " " + strings.Join(m.InReplyTo, " ")
		return &store.Message{ID: int64(m.UID), Account: pos.Account, MessageID: m.MessageID, Refs: refs, Subject: m.Subject, FromAddr: m.FromAddr, Date: m.Date}, m.Body.Text
	}
	tail, ok := strings.CutPrefix(screen, deskLetters)
	if !ok {
		return nil, ""
	}
	fields := strings.SplitN(tail, "~", 3)
	if len(fields) != 3 {
		return nil, ""
	}
	id, err := strconv.ParseInt(fields[1], 10, 64)
	if err != nil || id <= 0 {
		return nil, ""
	}
	m, err := s.eng.Store().Message(id)
	if err != nil || m == nil || boxes[m.Account] == nil || fields[2] != "" && fields[2] != m.Account {
		return nil, ""
	}
	bodies, err := s.eng.Store().Bodies([]int64{id})
	if err != nil {
		return nil, ""
	}
	body := bodies[id].Text
	if body == "" {
		body = mail.TextFromHTML(bodies[id].HTML)
	}
	if body == "" {
		body = m.Snippet
	}
	return m, body
}
func (s *Server) assistThread(q deskQuestion, boxes map[string]*store.MailConf) ([]deskCitation, string, bool) {
	var msgs []*store.Message
	var bodies, targets []string
	for i, target := range append([]string{q.Screen}, q.Thread...) {
		if slices.Contains(targets, target) {
			continue
		}
		m, body := s.assistLetter(target, boxes)
		if m == nil || strings.TrimSpace(body) == "" {
			if i == 0 {
				return nil, "", false
			}
			continue
		}
		if i > 0 && m.Account != msgs[0].Account {
			continue
		}
		msgs = append(msgs, m)
		bodies = append(bodies, body)
		targets = append(targets, target)
	}
	groups := deskThreads(msgs)
	var sources []deskCitation
	var data strings.Builder
	for i, m := range msgs {
		if i > 0 && (groups[0] == "" || groups[i] != groups[0]) {
			continue
		}
		title := deskExcerpt(m.Subject, 150)
		detail := m.Date.Local().Format("02.01.2006 15:04") + " · " + deskExcerpt(m.FromAddr, 120)
		sources = append(sources, deskCitation{Title: title, Detail: detail, Target: targets[i]})
		fmt.Fprintf(&data, "[%d] %s · %s\n%s\n", len(sources), title, detail, deskExcerpt(mail.DisplayText(bodies[i]), max(1200, 12000/len(msgs))))
	}
	return sources, data.String(), len(sources) > 0
}
