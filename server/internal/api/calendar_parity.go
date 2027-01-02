package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/auth"
	"github.com/PavluninVladimir/sema/server/internal/store"
	"github.com/PavluninVladimir/sema/server/internal/web"
)

type pwaCalendarContext struct{}

func browserCalendarAction(req actionRequest) bool {
	return req.ctx != nil && req.ctx.Value(pwaCalendarContext{}) == true
}

func (s *Server) pwaOwner(w http.ResponseWriter, r *http.Request) bool {
	if crossSite(r) {
		http.Error(w, "Запрос с чужого сайта", http.StatusForbidden)
		return false
	}
	id := s.auth.Identify(r)
	if id.Kind != "session" && id.Kind != "local" {
		http.Error(w, "Откройте Сёму в браузере как владелец", http.StatusForbidden)
		return false
	}
	return true
}

func pwaWrite(w http.ResponseWriter, r *http.Request) bool {
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if media != "application/json" {
		http.Error(w, "Запрос должен передавать JSON", http.StatusUnsupportedMediaType)
		return false
	}
	if crossSite(r) {
		http.Error(w, "Запрос с чужого сайта", http.StatusForbidden)
		return false
	}
	return requireHtmx(w, r)
}

func pwaCalendarScreen(screen string) bool {
	part, _, _ := strings.Cut(screen, "~")
	switch part {
	case calendarScreen, "calendar:day", "calendar:three", "calendar:work", "calendar:seven",
		"calendar:week", "calendar:month", "calendar:year", "calendar:agenda",
		"calendar:new", "calendar:event", "calendar:links", "calendar:from-mail", "calendar:hours", "calendar:colors", "calendar:google":
		return len(screen) <= 512
	}
	return false
}

func allowPWACalendarAction(action string) bool {
	switch action {
	case "calendar_save", "calendar_delete", "calendar_google_sync", "calendar_google_refresh",
		"desk_save_hours", "desk_save_colors", "desk_calendar_links", "desk_calendar_move", "desk_calendar_color", "desk_calendar_delete",
		"desk_invitation_reply", "desk_dismiss_cancellation", "desk_refresh_exchange", "calendar_availability",
		"calendar_exchange_sources", "calendar_people", "calendar_attendees", pwaCalendarPlanAction:
		return true
	}
	return false
}

func (s *Server) handlePWACalendar(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.pwaOwner(w, r) {
		return
	}
	if r.Method == http.MethodPost {
		s.savePWACalendar(w, r)
		return
	}
	screen := r.URL.Query().Get("screen")
	if screen == "" {
		screen = calendarScreen
	}
	if !pwaCalendarScreen(screen) {
		http.NotFound(w, r)
		return
	}
	s.eng.AdoptClientTimezone(r.Header.Get("X-Sema-TZ"))
	doc := &Document{Screen: screen, desk: true, deskLive: true}
	if err := s.buildCalendar(doc, screen, true); err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	pwaCalendarLinks(doc.Components)
	if pwaCalendarPlanScreen(screen) {
		for _, part := range doc.Components {
			if part.Style == "calendar-nav" && part.ID != "" {
				doc.ToolbarActions = append(doc.ToolbarActions, Action{Action: pwaCalendarPlanAction, Target: part.ID, Label: "✦ План дня"})
				break
			}
		}
	}
	zone := time.Local.String()
	if zone == "Local" || zone == "" {
		zone = r.Header.Get("X-Sema-TZ")
		if _, err := time.LoadLocation(zone); err != nil || zone == "" || zone == "Local" {
			zone = "UTC"
		}
	}
	response := struct {
		*Document
		Zone string `json:"calendarZone"`
	}{doc, zone}
	if r.Method != http.MethodGet {
		writeJSON(w, response)
		return
	}
	body, err := json.Marshal(response)
	if err != nil {
		http.Error(w, "Не удалось подготовить календарь", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	web.WriteMaybeGzip(w, r, append(body, '\n'))
}

func (s *Server) savePWACalendar(w http.ResponseWriter, r *http.Request) {
	if !pwaWrite(w, r) {
		return
	}
	var req actionRequest
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 192<<10))
	if err != nil || store.Strict(raw, &req, 5) != nil || !pwaCalendarScreen(req.Screen) || !allowPWACalendarAction(req.Action) {
		http.Error(w, "Недопустимая команда календаря", http.StatusBadRequest)
		return
	}
	if !s.allowAction(w, r, req) {
		return
	}
	if req.Action == "calendar_availability" {
		s.pwaCalendarAvailability(w, r, req)
		return
	}
	switch req.Action {
	case pwaCalendarPlanAction:
		s.pwaCalendarPlan(w, r, req)
		return
	case "calendar_exchange_sources", "calendar_people", "calendar_attendees":
		s.pwaCalendarEditorLookup(w, r, req)
		return
	}
	if req.Action == "calendar_delete" && req.Params["confirmed"] != "true" {
		http.Error(w, "Подтвердите удаление события", http.StatusUnprocessableEntity)
		return
	}
	mutation := r.WithContext(context.WithValue(r.Context(), pwaCalendarContext{}, true))
	target, err := s.executeSigned(mutation, req)
	if err != nil {
		status := http.StatusUnprocessableEntity
		if errors.Is(err, store.ErrCalendarRevision) {
			status = http.StatusConflict
		}
		http.Error(w, err.Error(), status)
		return
	}
	if target == "" {
		target = req.Screen
	}
	writeJSON(w, map[string]string{"screen": target})
}

func (s *Server) pwaCalendarAvailability(w http.ResponseWriter, r *http.Request, req actionRequest) {
	event, loaded := s.cachedAppointment(req.Target)
	account, ok := strings.CutPrefix(event.Calendar, "ews:")
	if loaded.IsZero() || !ok || !invitationStatus(event) || req.Params["version"] != meetingStamp(event) {
		http.Error(w, "Обновите приглашение в календаре", http.StatusConflict)
		return
	}
	day, err := time.ParseInLocation(time.DateOnly, req.Params["day"], time.Local)
	if err != nil {
		http.Error(w, "Проверьте дату", http.StatusBadRequest)
		return
	}
	addresses := strings.FieldsFunc(req.Params["extra"], func(r rune) bool {
		return r == ',' || r == ';' || r == '\n'
	})
	if len(addresses) > 20 || len(req.Params["extra"]) > 4096 {
		http.Error(w, "Слишком много адресов", http.StatusBadRequest)
		return
	}
	extra := make([]deskCitation, 0, len(addresses))
	for _, address := range addresses {
		address = strings.TrimSpace(address)
		extra = append(extra, deskCitation{Email: address, Title: address})
	}
	// Список календарей и занятость читаются у сотрудничающего ящика
	// Exchange. Остальные возможности Desk Assist здесь недоступны.
	q := deskQuestion{Account: account, Day: day.Format(time.DateOnly), Events: extra,
		Fields: map[string]string{"event": event.ID, "version": req.Params["version"]}}
	writeJSON(w, s.deskSchedule(r.Context(), q, s.eng.DeskMailConfigs()))
}

func (s *Server) pwaCalendarEditorLookup(w http.ResponseWriter, r *http.Request, req actionRequest) {
	part, _, _ := strings.Cut(req.Screen, "~")
	if part != "calendar:new" && part != "calendar:event" && part != "calendar:from-mail" {
		http.Error(w, "Откройте редактор события", http.StatusBadRequest)
		return
	}
	q := deskQuestion{Screen: "calendar-event", Account: req.Params["account"]}
	switch req.Action {
	case "calendar_exchange_sources":
		q.Op = "exchange"
	case "calendar_people":
		q.Op, q.Query = "people", req.Params["query"]
		if len(q.Query) > 1024 {
			http.Error(w, "Слишком длинный запрос к справочнику", http.StatusBadRequest)
			return
		}
	case "calendar_attendees":
		q.Op = "availability"
		q.Fields = make(map[string]string)
		for _, name := range []string{"zone", "attendees", "all_day", "start_date", "end_date", "start_time", "end_time"} {
			q.Fields[name] = req.Params[name]
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	writeJSON(w, s.deskAssist(ctx, q))
}

func pwaCalendarLinks(parts []Component) {
	for i := range parts {
		part := &parts[i]
		for j := range part.Actions {
			action := &part.Actions[j]
			if rest, ok := strings.CutPrefix(action.Target, "/api/meeting-file/"); ok && action.Action == "$open" {
				action.Target = "/api/pwa/calendar/file/" + rest
			}
		}
		pwaCalendarLinks(part.Children)
	}
}

func (s *Server) handlePWACalendarFile(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.pwaOwner(w, r) {
		return
	}
	name, data, ok := s.meetingFile(r.PathValue("id"), r.PathValue("file"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	writeClientAttachment(w, name, data)
}

func (s *Server) handlePWAAgenda(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.pwaOwner(w, r) {
		return
	}
	shared := r.Method == http.MethodGet && r.URL.Query().Get("share") == "1"
	if r.Method == http.MethodPut && !pwaWrite(w, r) {
		return
	}
	s.serveAgenda(w, r, shared, s.auth.Identify(r))
}

func pwaAgendaShare(w http.ResponseWriter, d agendaDay, id auth.Identity) {
	// Только подтверждённая сессия владельца может раскрыть данные другому
	// origin. Обычная выдача текущему локальному владельцу остаётся доступной.
	if d.Settings.Mode == store.ProfileLocal || id.Kind != "session" {
		http.Error(w, "Профиль не разрешает подключение из другого окна", http.StatusForbidden)
		return
	}
	writeJSON(w, struct {
		Visibility string       `json:"visibility"`
		Tasks      bool         `json:"tasks"`
		Items      []agendaItem `json:"items"`
		Partial    bool         `json:"partial"`
		Pending    int          `json:"pending"`
	}{d.Settings.Visibility, d.Settings.Tasks, d.Items, d.Partial, d.Pending})
}
