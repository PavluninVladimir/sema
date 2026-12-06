package api

// Общий поиск ⌘K / Ctrl+K и «/» (ux-audit-fixes 6.7): одно окно, в котором
// находится раздел меню, настройка из индекса и любой разговор, даже не
// стоящий в меню. Своего поиска у ручки нет: разделы — пункты того же меню,
// настройки и сущности — тот же индекс, что у поиска «Настроек», чаты — тот
// же список. Ручка только сводит их в один короткий список.

import (
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"
)

// jumpPath — адрес ручки: под /api/ui, значит токену хватает права «ui».
const jumpPath = "/api/ui/jump"

// jumpLimit — сколько строк в окне: длиннее список не читают, а уточняют.
const jumpLimit = 12

// jumpHit — одна строка окна: куда ведёт, как называется, где лежит.
type jumpHit struct {
	Addr  string `json:"addr"`
	Title string `json:"title"`
	Where string `json:"where,omitempty"`
	Kind  string `json:"kind"` // раздел | настройка | чат
}

func (s *Server) handleJump(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if utf8.RuneCountInString(q) > 80 {
		q = clipRunes(q, 80)
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, s.jump(q, !s.mayAdmin(r)))
}

// jump — сводка: сначала разделы меню, потом чаты, потом настройки.
func (s *Server) jump(q string, guest bool) []jumpHit {
	words := queryWords(q)
	if len(words) == 0 {
		return []jumpHit{}
	}
	out := []jumpHit{}
	seen := map[string]bool{}
	add := func(h jumpHit) {
		if h.Addr == "" || seen[h.Addr] || len(out) >= jumpLimit {
			return
		}
		seen[h.Addr] = true
		out = append(out, h)
	}
	matches := func(text string) bool {
		t := normText(text)
		for _, w := range words {
			if !strings.Contains(t, w) {
				return false
			}
		}
		return true
	}

	var opts []screenOpt
	opts = append(opts, asPrefetch()) // ничего наружу: только то, что уже есть
	if guest {
		opts = append(opts, asGuest())
	}
	// меню — то же, что видит человек: разделы и ящики; чаты меню
	// показывает не все, их берём списком ниже. Экран — самый лёгкий из
	// тех, при которых меню собирается целиком
	if doc, err := s.buildScreenForPhone(purgedScreen, "", "", 1, false, false, opts...); err == nil {
		var walk func(list []Screen, where string)
		walk = func(list []Screen, where string) {
			for _, э := range list {
				if strings.HasPrefix(э.ID, "chat") || strings.HasPrefix(э.ID, "чаты:") || э.ID == "ask" {
					continue
				}
				if matches(э.Title + " " + э.Words) {
					add(jumpHit{Addr: э.ID, Title: э.Title, Where: where, Kind: "раздел"})
				}
				walk(э.Children, э.Title)
			}
		}
		walk(doc.Screens, "")
	}
	if chats, err := s.eng.Store().Chats(); err == nil {
		for _, c := range chats {
			if matches(c.Title) {
				where := "Чаты"
				if c.Parent > 0 {
					where = "Чаты · ветка"
				}
				add(jumpHit{Addr: "chat:" + strconv.FormatInt(c.ID, 10), Title: c.Title, Where: where, Kind: "чат"})
			}
		}
	}
	// разделы настроек и сам индекс: то же, что находит поиск «Настроек»
	doc := &Document{guest: guest, offline: true}
	s.sectionIndex(doc)
	for _, c := range s.foundInSettings(doc.sections, q, guest) {
		add(jumpHit{Addr: c.Actions[0].Target, Title: c.Subtitle, Where: "Настройки", Kind: "раздел"})
	}
	idx := s.settingsIndex()
	entities, settings := idx.find(words, guest)
	// вкладки экранов по имени: «папки» — вкладка «Папки» каждого ящика
	if idx != nil {
		for _, tab := range idx.Tabs {
			if guest && tab.Admin {
				continue
			}
			name := normText(tab.Title)
			all := true
			for _, w := range words {
				all = all && hasWordPrefix(name, w)
			}
			if all {
				add(jumpHit{Addr: tab.Addr, Title: tab.Title, Where: strings.Join(tab.Path, " → "), Kind: "раздел"})
			}
		}
	}
	for i, e := range entities {
		if i >= 4 {
			break
		}
		add(jumpHit{Addr: e.Addr, Title: e.Title, Where: strings.Join(e.Path, " → "), Kind: "раздел"})
	}
	// экран, чьё собственное имя — последний шаг пути — совпал с запросом:
	// «папки» — это вкладка «Папки» ящика, а не каждая настройка, у которой
	// слово встретилось в подсказке
	for _, e := range settings {
		if len(e.Path) < 2 {
			continue
		}
		last := normText(e.Path[len(e.Path)-1])
		all := true
		for _, w := range words {
			all = all && hasWordPrefix(last, w)
		}
		if all {
			add(jumpHit{Addr: e.Addr, Title: e.Path[len(e.Path)-1],
				Where: strings.Join(e.Path[:len(e.Path)-1], " → "), Kind: "раздел"})
		}
	}
	for _, g := range groupSettings(settings) {
		add(jumpHit{Addr: withHighlight(g.e.Addr, g.e.Anchor), Title: g.e.Title,
			Where: strings.Join(g.e.Path, " → "), Kind: "настройка"})
	}
	return out
}
