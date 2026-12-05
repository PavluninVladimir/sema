package api

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/google"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

const (
	calendarGoogleID     = "calendar.google.client_id"
	calendarGoogleSecret = "calendar.google.client_secret"
	calendarCallbackPath = "/api/calendar/google/callback"
)

type calendarOAuthLink struct {
	consent google.CalendarConsent
	who     string
	expires time.Time
}

type calendarTokenStore struct{ st *store.Store }

func (s calendarTokenStore) Setting(key, def string) string { return s.st.SecretSetting(key, def) }
func (s calendarTokenStore) SetSetting(key, value string) error {
	return s.st.SetSecretSetting(key, value)
}

func (s *Server) newCalendarOAuth() *google.OAuth {
	st := s.eng.Store()
	return google.CalendarOAuth(st.Setting(calendarGoogleID, ""), st.SecretSetting(calendarGoogleSecret, ""),
		calendarTokenStore{st})
}

// googleCalendar используется под calendarMu, включая обновление кэша токена.
func (s *Server) googleCalendar() (calendar.Provider, error) {
	if s.eng.Store().SecretSetting(google.CalendarRefreshKey, "") == "" {
		return nil, fmt.Errorf("подключите Google Календарь в настройках")
	}
	if s.calendarProvider == nil {
		s.calendarProvider = calendar.NewGoogle(s.newCalendarOAuth().AccessToken)
	}
	return s.calendarProvider, nil
}

func (s *Server) beginCalendarGoogle(w http.ResponseWriter, r *http.Request) {
	if !s.allowScreen(w, r, calendarScreen) {
		return
	}
	s.calendarMu.Lock()
	defer s.calendarMu.Unlock()
	oauth := s.newCalendarOAuth()
	if oauth.ClientID == "" || oauth.ClientSecret == "" {
		http.Error(w, "сохраните OAuth Client ID и секрет Google", http.StatusBadRequest)
		return
	}
	origin := s.requestOrigin(r)
	address, consent := oauth.BeginCalendarConsent(origin + calendarCallbackPath)
	s.calendarPending = &calendarOAuthLink{consent: consent, who: s.auth.Identify(r).Who, expires: time.Now().Add(10 * time.Minute)}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	http.Redirect(w, r, address, http.StatusSeeOther)
}

func (s *Server) finishCalendarGoogle(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if !s.allowScreen(w, r, calendarScreen) {
		return
	}
	s.calendarMu.Lock()
	defer s.calendarMu.Unlock()
	pending := s.calendarPending
	state, code := r.URL.Query().Get("state"), r.URL.Query().Get("code")
	if pending == nil || pending.expires.Before(time.Now()) || pending.who != s.auth.Identify(r).Who ||
		pending.consent.Callback != s.requestOrigin(r)+calendarCallbackPath ||
		subtle.ConstantTimeCompare([]byte(state), []byte(pending.consent.State)) != 1 || code == "" {
		http.Error(w, "запрос на подключение календаря истёк или не подтверждён", http.StatusBadRequest)
		return
	}
	s.calendarPending = nil
	if err := s.newCalendarOAuth().FinishCalendarConsent(r.Context(), pending.consent, code); err != nil {
		http.Error(w, "не удалось завершить подключение Google Календаря", http.StatusBadGateway)
		return
	}
	s.calendarProvider = nil
	http.Redirect(w, r, "/#screen=calendar:google", http.StatusSeeOther)
}

func (s *Server) buildCalendarGoogle(doc *Document) error {
	doc.Heading = "Подключение календаря"
	st := s.eng.Store()
	client := st.Setting(calendarGoogleID, "")
	doc.Components = append(doc.Components, Component{Type: "form", ID: "calendar-google",
		Title: "Google Календарь",
		Fields: []Field{
			{Type: "text", Name: "client_id", Label: "OAuth Client ID", Value: client},
			{Type: "secure", Name: "client_secret", Label: "Секрет OAuth",
				Hint: "Оставьте пустым, чтобы сохранить действующий секрет"},
		},
		Submit: &Action{Action: "calendar_google_config", Label: "Сохранить параметры", Style: "primary"}})
	doc.Components = append(doc.Components, Component{Type: "text",
		Text: "В Google Cloud укажите для веб-клиента адрес возврата этого сайта " + calendarCallbackPath})
	if client != "" {
		doc.Components = append(doc.Components, Component{Type: "button", Actions: []Action{
			{Action: "$open", Target: "/api/calendar/google/authorize", Label: "Подключить Google"},
		}})
	}
	if st.SecretSetting(google.CalendarRefreshKey, "") == "" {
		return nil
	}
	doc.Components = append(doc.Components, Component{Type: "button", Actions: []Action{{
		Action: "calendar_google_list", Label: "Получить календари",
	}}})
	list, err := st.CalendarCollections()
	if err != nil {
		return err
	}
	for _, col := range list {
		mode := "Доступно редактирование"
		if !col.Writable {
			mode = "Только чтение"
		}
		doc.Components = append(doc.Components, Component{Type: "row", Subtitle: col.Title, Meta: mode,
			Actions: []Action{{Action: "calendar_google_sync", Target: col.ID, Label: "Синхронизировать"}}})
	}
	return nil
}

func (s *Server) googleCalendarActions(req actionRequest) (string, error) {
	const settings = "calendar:google"
	s.calendarMu.Lock()
	defer s.calendarMu.Unlock()
	st := s.eng.Store()
	switch req.Action {
	case "calendar_google_config":
		id := strings.TrimSpace(req.Params["client_id"])
		key := strings.TrimSpace(req.Params["client_secret"])
		if id == "" || len(id) > 400 || len(key) > 400 {
			return "", fmt.Errorf("проверьте параметры OAuth")
		}
		if id != st.Setting(calendarGoogleID, "") {
			if err := st.SetSecretSetting(google.CalendarRefreshKey, ""); err != nil {
				return "", err
			}
			if err := st.SetSetting(calendarGoogleID, id); err != nil {
				return "", err
			}
		}
		if key != "" {
			if err := st.SetSecretSetting(calendarGoogleSecret, key); err != nil {
				return "", err
			}
		}
		s.calendarPending, s.calendarProvider = nil, nil
		return settings, nil
	case "calendar_google_list":
		provider, err := s.googleCalendar()
		if err != nil {
			return "", err
		}
		list, err := provider.CalendarList(req.ctx)
		if err != nil {
			return "", err
		}
		return settings, st.SaveCalendarCollections(list)
	case "calendar_google_sync", "calendar_google_refresh":
		provider, err := s.googleCalendar()
		if err != nil {
			return "", err
		}
		list, err := st.CalendarCollections()
		if err != nil {
			return "", err
		}
		for _, col := range list {
			if req.Action == "calendar_google_sync" && col.ID != req.Target {
				continue
			}
			cursor, fullAt, err := st.CalendarCursor("google:" + col.ID)
			if err != nil {
				return "", err
			}
			if req.Action == "calendar_google_refresh" && cursor == "" {
				continue
			}
			if err := s.syncGoogleCalendar(req.ctx, provider, col, cursor, fullAt); err != nil {
				return "", err
			}
			if req.Action == "calendar_google_sync" {
				return calendarScreen, nil
			}
		}
		if req.Action == "calendar_google_sync" {
			return "", fmt.Errorf("календарь не найден, обновите список календарей")
		}
		return calendarScreen, nil
	default:
		return "", errUnhandled
	}
}

func (s *Server) syncGoogleCalendar(ctx context.Context, provider calendar.Provider, col calendar.Collection, cursor string, fullAt time.Time) error {
	now := time.Now()
	if now.Sub(fullAt) >= 30*24*time.Hour {
		cursor = ""
	}
	changes, err := provider.Pull(ctx, col, cursor, now)
	if errors.Is(err, calendar.ErrCursorExpired) {
		cursor = ""
		changes, err = provider.Pull(ctx, col, cursor, now)
	}
	if err != nil {
		return err
	}
	if cursor == "" {
		fullAt = now
	}
	return s.eng.Store().ApplyCalendarChanges("google:"+col.ID, changes, cursor == "", fullAt)
}

func (s *Server) googleCalendarCollection(id string) (calendar.Collection, error) {
	list, err := s.eng.Store().CalendarCollections()
	if err != nil {
		return calendar.Collection{}, err
	}
	for _, col := range list {
		if id == "google:"+col.ID {
			return col, nil
		}
	}
	return calendar.Collection{}, fmt.Errorf("календарь не найден, обновите список календарей")
}
