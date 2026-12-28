package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/llm"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

const pwaCalendarPlanAction = "calendar_day_plan"
const planEventPrefix = "calendar:event~"

func pwaCalendarPlanScreen(screen string) bool {
	part, _, _ := strings.Cut(screen, "~")
	switch part {
	case calendarScreen, "calendar:day", "calendar:three", "calendar:week", "calendar:work", "calendar:seven", "calendar:month", "calendar:year":
		return true
	}
	return false
}

func (s *Server) pwaCalendarPlan(w http.ResponseWriter, r *http.Request, req actionRequest) {
	date, err := time.ParseInLocation(time.DateOnly, req.Target, time.Local)
	_, selected, _ := strings.Cut(req.Screen, "~")
	var refs []string
	if !pwaCalendarPlanScreen(req.Screen) || err != nil || date.Format(time.DateOnly) != req.Target ||
		(selected != "" && selected != req.Target) || len(req.Params) != 1 ||
		store.Strict([]byte(req.Params["events"]), &refs, 2) != nil || len(refs) > 40 {
		http.Error(w, "Выберите дату и календари.", http.StatusBadRequest)
		return
	}
	for _, ref := range refs {
		if !strings.HasPrefix(ref, planEventPrefix) || len(ref) <= len(planEventPrefix) || len(ref) > 512 {
			http.Error(w, "Некорректная ссылка на событие.", http.StatusBadRequest)
			return
		}
	}
	sources, err := s.pwaPlanSources(date, refs)
	if err != nil {
		http.Error(w, "Не удалось прочитать встречи. Повторите запрос.", http.StatusInternalServerError)
		return
	}
	// Ограничение относится к модели и её фактическому транспорту во всех
	// режимах профиля, включая обычный, где другие операции могут идти наружу.
	ctx := llm.WithLocalModels(r.Context(), func() bool { return true })
	ctx, cancel := context.WithTimeout(ctx, 50*time.Second)
	defer cancel()
	deskOperation(r, "plan")
	writeJSON(w, s.deskAssist(ctx, deskQuestion{Op: "plan", Day: req.Target, Events: sources}))
}

func (s *Server) pwaPlanSources(day time.Time, refs []string) ([]deskCitation, error) {
	if len(refs) == 0 {
		return nil, nil
	}
	end := day.AddDate(0, 0, 1)
	stored, err := s.eng.Store().CalendarEvents(day, end)
	if err != nil {
		return nil, err
	}
	calendars, err := s.googleCalendarCollections()
	if err != nil {
		// Список календарей Desk в этом случае тоже ограничен местными событиями.
		calendars = nil
	}
	visible := map[string]bool{"local": true}
	for _, collection := range calendars {
		visible[collection.Key()] = true
	}
	events := make(map[string]calendar.Event, len(stored))
	for _, event := range stored {
		if visible[event.Calendar] {
			events[event.ID] = event
		}
	}
	var picked []calendar.Event
	seen := make(map[string]bool, len(refs))
	for _, ref := range refs {
		id := strings.TrimPrefix(ref, planEventPrefix)
		if seen[id] {
			continue
		}
		seen[id] = true
		event := events[id]
		if event.ID == "" && strings.HasPrefix(id, "ews-") {
			// Только уже загруженный кэш подключённого ящика.
			event, _ = s.cachedAppointment(id)
		}
		if event.ID == id && event.InviteStatus != "Cancelled" && overlapsMeeting(event, day, end) {
			picked = append(picked, event)
		}
	}
	var out []deskCitation
	for _, group := range deskAgenda(day, end, picked).Children {
		for _, item := range group.Children {
			out = append(out, deskCitation{Title: item.Title, Detail: item.Text, Target: item.Actions[0].Target})
		}
	}
	return out, nil
}
