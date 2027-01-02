package api

import (
	"cmp"
	"context"
	"io"
	"mime"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/auth"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

type agendaRoute = store.AgendaRoute

type agendaForm struct {
	Settings store.AgendaSettings `json:"settings"`
	Revision string               `json:"revision"`
}
type agendaCalendar struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Writable bool   `json:"writable"`
}
type agendaItem struct {
	Kind      string `json:"kind"`
	Title     string `json:"title"`
	Start     string `json:"start,omitempty"`
	End       string `json:"end,omitempty"`
	AllDay    bool   `json:"allDay"`
	Busy      bool   `json:"busy"`
	Technical bool   `json:"technical"`
}
type agendaDay struct {
	agendaForm
	Calendars []agendaCalendar `json:"calendars"`
	Items     []agendaItem     `json:"items"`
	Partial   bool             `json:"partial"`
	Pending   int              `json:"pending"`
}

func (s *Server) agendaRoutes() []agendaRoute {
	a, _, err := s.eng.Store().AgendaSettings()
	if err != nil || a.Mode == store.ProfileLocal || !distinctAgendaRoutes(a.Routes) {
		return nil
	}
	return a.Routes
}

// Два подключения к одному Google Calendar дают разные локальные ключи.
// Нельзя выдавать одной фактической паре два независимых кода резерва.
func distinctAgendaRoutes(routes []agendaRoute) bool {
	physical := func(key string) string {
		if rest, ok := strings.CutPrefix(key, "google:"); ok {
			if _, id, ok := strings.Cut(rest, ":"); ok && id != "" {
				return "google:" + id
			}
		}
		return key
	}
	seen := make(map[agendaRoute]bool, len(routes))
	for _, r := range routes {
		pair := agendaRoute{From: physical(r.From), To: physical(r.To)}
		if pair.From == pair.To || seen[pair] {
			return false
		}
		seen[pair] = true
	}
	return true
}

func (s *Server) agendaCalendars() ([]agendaCalendar, error) {
	list := []agendaCalendar{{"local", "Календарь Сёмы", true}}
	google, err := s.googleCalendarCollections()
	if err != nil {
		return nil, err
	}
	for _, c := range google {
		list = append(list, agendaCalendar{c.Key(), c.Title + " · " + c.Account, c.Writable && !s.eng.MailboxReadOnly(c.Account)})
	}
	for name, conf := range s.eng.DeskMailConfigs() {
		if conf != nil && conf.Auth == store.AuthEWS {
			list = append(list, agendaCalendar{"ews:" + name, "Exchange · " + name, !s.eng.MailboxReadOnly(name)})
		}
	}
	if s.eng.FederationOn() {
		for _, r := range s.eng.Federation().Rules() {
			if r.Operation == store.AgendaReserve && r.Direction == "out" && r.Mode != "deny" && r.Until > time.Now().Unix() && r.Remaining > 0 && len(r.Peer) >= 8 {
				list = append(list, agendaCalendar{"remote:" + r.ID, "Другой Сёма · " + r.Peer[:8] + " · " + r.Resource, true})
			}
		}
	}
	slices.SortFunc(list[1:], func(a, b agendaCalendar) int { return cmp.Compare(a.ID, b.ID) })
	return list, nil
}

func validAgendaRoutes(a store.AgendaSettings, calendars []agendaCalendar) bool {
	if !a.Valid() || !distinctAgendaRoutes(a.Routes) {
		return false
	}
	access := map[string]bool{}
	for _, c := range calendars {
		access[c.ID] = c.Writable
	}
	for _, r := range a.Routes {
		_, ok := access[r.From]
		if !ok || strings.HasPrefix(r.From, "remote:") || !access[r.To] || (strings.HasPrefix(r.To, "remote:") && a.Mode != store.ProfileHybrid) {
			return false
		}
	}
	return true
}

func (s *Server) handleDeskAgenda(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	identity := s.auth.Identify(r)
	if identity.Kind != "desk" {
		http.Error(w, "Только в приложении на Mac", 403)
		return
	}
	s.serveAgenda(w, r, false, identity)
}

func (s *Server) serveAgenda(w http.ResponseWriter, r *http.Request, shared bool, identity auth.Identity) {
	st := s.eng.Store()
	calendars, err := s.agendaCalendars()
	if err != nil {
		http.Error(w, "Не удалось проверить календари", 503)
		return
	}
	if r.Method == http.MethodPut {
		var form agendaForm
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
		media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || media != "application/json" || store.Strict(raw, &form, 6) != nil || !validAgendaRoutes(form.Settings, calendars) {
			http.Error(w, "Проверьте режим и доступ к календарям", 400)
			return
		}
		mark := st.LastChange()
		if err = st.SaveAgendaSettings(form.Settings, form.Revision); err != nil {
			if err == store.ErrSettingsStale {
				http.Error(w, "Параметры изменились, обновите повестку", 409)
				return
			}
			http.Error(w, "Не удалось сохранить параметры", 500)
			return
		}
		st.SignChanges(mark, whoActs(identity), "Все пространства · Настройки")
		s.dropSettingsIndex()
		writeJSON(w, map[string]bool{"ok": true})
		return
	}
	tz := r.URL.Query().Get("tz")
	zone, err := time.LoadLocation(tz)
	if tz == "" || err != nil {
		http.Error(w, "Проверьте часовой пояс", 400)
		return
	}
	day, err := time.ParseInLocation(time.DateOnly, r.URL.Query().Get("date"), zone)
	if err != nil {
		http.Error(w, "Проверьте дату", 400)
		return
	}
	a, rev, err := st.AgendaSettings()
	if err != nil {
		http.Error(w, "Не удалось проверить разрешения", 503)
		return
	}
	d := agendaDay{agendaForm: agendaForm{a, rev}, Calendars: calendars, Items: []agendaItem{}, Partial: a.Visibility == "hidden"}
	if d.Pending, err = st.AgendaPendingCount(); err != nil {
		d.Partial = true
	}
	if a.Visibility != "hidden" {
		s.appendAgendaEvents(&d, day)
	}
	if a.Tasks {
		tasks, err := st.PersonalTasks(false)
		if err != nil {
			d.Partial = true
		}
		for _, t := range tasks {
			if t.Due == day.Format(time.DateOnly) {
				d.Items = append(d.Items, agendaItem{Kind: "task", Title: t.Title, AllDay: true})
			}
		}
	}
	currentCalendars, err := s.agendaCalendars()
	if err != nil || !slices.Equal(calendars, currentCalendars) {
		http.Error(w, "Доступ к календарям изменился", 409)
		return
	}
	if _, current, err := st.AgendaSettings(); err != nil || current != rev {
		http.Error(w, "Разрешения изменились", 409)
		return
	}
	if shared {
		pwaAgendaShare(w, d, identity)
		return
	}
	writeJSON(w, d)
}

// В общий обзор попадают только данные с действующим подключением.
// Кэш Exchange здесь не запускает синхронизацию с почтовым сервисом.
func (s *Server) appendAgendaEvents(d *agendaDay, day time.Time) {
	end := day.AddDate(0, 0, 1)
	visible := map[string]bool{}
	for _, c := range d.Calendars {
		visible[c.ID] = true
		if strings.HasPrefix(c.ID, "google:") {
			synced, ok := s.agendaGoogleSync.Load(c.ID)
			cursor, full, err := s.eng.Store().CalendarCursor(c.ID)
			if !ok || err != nil || cursor == "" || time.Since(synced.(time.Time)) > time.Duration(s.eng.Store().SettingInt(agendaPollSeconds))*time.Second || day.Before(full.AddDate(0, -3, 0)) || end.After(full.AddDate(1, 0, 0)) {
				d.Partial = true
				delete(visible, c.ID)
			}
		}
	}
	events, err := s.eng.Store().CalendarEvents(day, end)
	if err != nil {
		d.Partial = true
		return
	}
	for name, conf := range s.eng.DeskMailConfigs() {
		if conf == nil || conf.Auth != store.AuthEWS {
			continue
		}
		key := deskMailboxKey(name, conf)
		key.from, key.to = meetingPeriod(s.calendarTime(), day)
		for key.from.Before(end) {
			cached := s.deskData.meetings.get(key, nil)
			age := key.interval
			if age <= 0 {
				age = time.Duration(s.eng.Store().SettingInt(agendaPollSeconds)) * time.Second
			}
			if cached.problem != "" || cached.loaded.IsZero() || cached.invalidated || cached.loading || time.Since(cached.loaded) > age {
				d.Partial = true
			} else {
				for _, e := range cached.items {
					if overlapsMeeting(e, day, end) {
						events = append(events, e)
					}
				}
			}
			key.from = key.to
			key.to = key.from.AddDate(1, 0, 0)
		}
	}
	// Ключ первичной записи остаётся в ядре. Свернуть можно лишь резерв,
	// для которого в этой же выборке действительно есть первичная запись.
	type interval struct{ start, end time.Time }
	originals := map[string]interval{}
	for _, e := range events {
		if visible[e.Calendar] && e.InviteStatus != "Decline" && e.ID != "" {
			if start, end, ok := e.ReservationTimes(); ok {
				originals[e.ID] = interval{start, end}
			}
		}
	}
	for _, e := range events {
		if !visible[e.Calendar] || e.InviteStatus == "Cancelled" || e.InviteStatus == "Decline" {
			continue
		}
		source, technical := s.agendaBlockSource(e)
		if orig, ok := originals[source]; ok && technical && !e.AgendaFree && orig.start.Equal(e.Start) && orig.end.Equal(e.End) {
			continue
		}
		item := agendaItem{Kind: "event", Title: "Занято", Busy: !e.AgendaFree, AllDay: e.AllDay, Technical: technical}
		if d.Settings.Visibility == "busy" && !item.Busy {
			continue
		}
		if d.Settings.Visibility == "details" && !technical {
			item.Title = e.Title
		}
		if !e.AllDay {
			item.Start = e.Start.In(day.Location()).Format(time.RFC3339)
			item.End = e.End.In(day.Location()).Format(time.RFC3339)
		}
		d.Items = append(d.Items, item)
	}
}

// Повторяем чтение только для календарей, которые владелец уже
// синхронизировал. Список доступных календарей сам по себе такого права не даёт.
func (s *Server) pollVisibleGoogle(ctx context.Context, seen map[string]bool) {
	settings, _, err := s.eng.Store().AgendaSettings()
	if err != nil || settings.Visibility == "hidden" {
		return
	}
	cols, err := s.googleCalendarCollections()
	if err != nil {
		return
	}
	for _, col := range cols {
		if ctx.Err() != nil {
			return
		}
		if seen[col.Key()] {
			continue
		}
		func() {
			s.calendarMu.Lock()
			defer s.calendarMu.Unlock()
			settings, _, err := s.eng.Store().AgendaSettings()
			if err != nil || settings.Visibility == "hidden" {
				return
			}
			cursor, full, err := s.eng.Store().CalendarCursor(col.Key())
			if err != nil || cursor == "" {
				return
			}
			c, err := s.googleCalendarCollection(col.Key())
			if err != nil {
				return
			}
			provider, err := s.googleCalendar(c.Account)
			if err != nil {
				return
			}
			pull, cancel := context.WithTimeout(ctx, 90*time.Second)
			defer cancel()
			_ = s.syncGoogleCalendar(pull, provider, c, cursor, full)
		}()
	}
}
