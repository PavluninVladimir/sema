package api

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/config"
	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/google"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

const (
	calendarGoogleID     = "client_id"
	calendarGoogleSecret = "client_secret"
	calendarCallbackPath = "/api/calendar/google/callback"
)

type calendarOAuthLink struct {
	consent      google.CalendarConsent
	account, who string
	expires      time.Time
}

type calendarTokenStore struct {
	st     *store.Store
	prefix string
}

func (s calendarTokenStore) Setting(key, def string) string {
	return s.st.SecretSetting(s.prefix+key, def)
}
func (s calendarTokenStore) SetSetting(key, value string) error {
	return s.st.SetSecretSetting(s.prefix+key, value)
}

func (s *Server) newCalendarOAuth(account string) *google.OAuth {
	st := s.eng.Store()
	prefix := store.CalendarSettingsPrefix(account)
	return google.CalendarOAuth(st.Setting(prefix+calendarGoogleID, ""), st.SecretSetting(prefix+calendarGoogleSecret, ""),
		calendarTokenStore{st: st, prefix: prefix})
}

func (s *Server) hasCalendarToken(account string) bool {
	st := s.eng.Store()
	prefix := store.CalendarSettingsPrefix(account)
	owner := st.Setting(prefix+"owner_email", "")
	return owner != "" && strings.EqualFold(owner, s.eng.MailConf(account).Username) &&
		st.SecretSetting(prefix+google.CalendarRefreshKey, "") != ""
}

// googleCalendar используется под calendarMu, включая обновление кэша токена.
func (s *Server) googleCalendar(account string) (calendar.Provider, error) {
	if _, err := s.calendarMailAccount(account); err != nil {
		return nil, err
	}
	if err := engine.RequireSource(s.eng.Store(), "calendar", account); err != nil {
		return nil, err
	}
	if !s.hasCalendarToken(account) {
		return nil, fmt.Errorf("подключите календарь в настройках этой почтовой учётной записи")
	}
	if s.calendarProviders == nil {
		s.calendarProviders = make(map[string]calendar.Provider)
	}
	if s.calendarProviders[account] == nil {
		oauth := s.newCalendarOAuth(account)
		s.calendarProviders[account] = calendar.NewGoogle(func(ctx context.Context) (string, error) {
			if err := engine.RequireSource(s.eng.Store(), "calendar", account); err != nil {
				return "", err
			}
			return oauth.AccessToken(ctx)
		})
	}
	return s.calendarProviders[account], nil
}

func (s *Server) beginCalendarGoogle(w http.ResponseWriter, r *http.Request) {
	if !s.allowScreen(w, r, calendarScreen) {
		return
	}
	account, err := s.calendarMailAccount(r.URL.Query().Get("account"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.calendarMu.Lock()
	defer s.calendarMu.Unlock()
	if err := engine.RequireSource(s.eng.Store(), "calendar", account.Name); err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	oauth := s.newCalendarOAuth(account.Name)
	if oauth.ClientID == "" || oauth.ClientSecret == "" {
		http.Error(w, "сохраните OAuth Client ID и секрет Google", http.StatusBadRequest)
		return
	}
	origin := s.requestOrigin(r)
	address, consent := oauth.BeginCalendarConsent(origin+calendarCallbackPath, s.eng.MailConf(account.Name).Username)
	s.calendarPending = &calendarOAuthLink{consent: consent, account: account.Name,
		who: s.auth.Identify(r).Who, expires: time.Now().Add(10 * time.Minute)}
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
	if _, err := s.calendarMailAccount(pending.account); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := engine.RequireSource(s.eng.Store(), "calendar", pending.account); err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	email := s.eng.MailConf(pending.account).Username
	if err := s.newCalendarOAuth(pending.account).FinishCalendarConsent(r.Context(), pending.consent, code, email); err != nil {
		http.Error(w, "не удалось завершить подключение. Выберите тот же аккаунт Google, что в настройках почты", http.StatusBadGateway)
		return
	}
	if err := s.eng.Store().SetSetting(store.CalendarSettingsPrefix(pending.account)+"owner_email", email); err != nil {
		http.Error(w, "не удалось сохранить привязку учётной записи", http.StatusInternalServerError)
		return
	}
	delete(s.calendarProviders, pending.account)
	http.Redirect(w, r, "/#screen="+url.QueryEscape(entityAddr(mailScreen, pending.account, mailTabSync)), http.StatusSeeOther)
}

func (s *Server) buildCalendarGoogle(doc *Document, acc config.Mail) error {
	st := s.eng.Store()
	client := st.Setting(store.CalendarSettingsPrefix(acc.Name)+calendarGoogleID, "")
	doc.Components = append(doc.Components, Component{Type: "form", ID: "calendar-google",
		Title: "Календарь Google",
		Fields: []Field{
			{Type: "text", Name: "client_id", Label: "OAuth Client ID", Value: client},
			{Type: "secure", Name: "client_secret", Label: "Секрет OAuth",
				Hint: "Оставьте пустым, чтобы сохранить действующий секрет"},
		},
		Submit: &Action{Action: "calendar_google_config", Target: acc.Name, Label: "Сохранить параметры", Style: "primary"}})
	doc.Components = append(doc.Components, Component{Type: "text",
		Text: "Включите Google Calendar API и People API. Укажите для веб-клиента адрес возврата " + calendarCallbackPath})
	if client != "" {
		doc.Components = append(doc.Components, Component{Type: "button", Actions: []Action{
			{Action: "$open", Target: "/api/calendar/google/authorize?account=" + url.QueryEscape(acc.Name), Label: "Подключить Google"},
		}})
	}
	if !s.hasCalendarToken(acc.Name) {
		return nil
	}
	doc.Components = append(doc.Components, Component{Type: "button", Actions: []Action{{
		Action: "calendar_google_list", Target: acc.Name, Label: "Получить календари",
	}}})
	list, err := st.CalendarCollections(acc.Name)
	if err != nil {
		return err
	}
	for _, col := range list {
		mode := "Доступно редактирование"
		if !col.Writable {
			mode = "Только чтение"
		}
		doc.Components = append(doc.Components, Component{Type: "row", Subtitle: col.Title, Meta: mode,
			Actions: []Action{{Action: "calendar_google_sync", Target: col.Key(), Label: "Синхронизировать"}}})
	}
	return nil
}

func (s *Server) googleCalendarActions(req actionRequest) (string, error) {
	s.calendarMu.Lock()
	defer s.calendarMu.Unlock()
	st := s.eng.Store()
	switch req.Action {
	case "calendar_google_contacts":
		account, err := s.calendarMailAccount(req.Target)
		if err != nil {
			return "", err
		}
		if !s.hasCalendarToken(account.Name) {
			return "", fmt.Errorf("подключите Google из настроек этой почтовой учётной записи")
		}
		if err := engine.RequireSource(st, "calendar", account.Name); err != nil {
			return "", err
		}
		contacts, err := s.newCalendarOAuth(account.Name).AddressBook(req.ctx)
		if err != nil {
			return "", err
		}
		return accountSyncPage("contacts", account.Name), st.SaveAddressBook(account.Name, contacts)
	case "calendar_google_config", "calendar_google_list":
		account, err := s.calendarMailAccount(req.Target)
		if err != nil {
			return "", err
		}
		page := entityAddr(mailScreen, account.Name, mailTabSync)
		if req.Action == "calendar_google_config" {
			return page, s.saveCalendarGoogleConfig(account.Name, req.Params)
		}
		provider, err := s.googleCalendar(account.Name)
		if err != nil {
			return "", err
		}
		list, err := provider.CalendarList(req.ctx)
		if err != nil {
			return "", err
		}
		for i := range list {
			list[i].Account = account.Name
		}
		return page, st.SaveCalendarCollections(account.Name, list)
	case "calendar_google_sync", "calendar_google_refresh":
		list, err := s.googleCalendarCollections()
		if err != nil {
			return "", err
		}
		for _, col := range list {
			if req.Action == "calendar_google_sync" && col.Key() != req.Target {
				continue
			}
			cursor, fullAt, err := st.CalendarCursor(col.Key())
			if err != nil {
				return "", err
			}
			if req.Action == "calendar_google_refresh" && cursor == "" {
				continue
			}
			provider, err := s.googleCalendar(col.Account)
			if req.Action == "calendar_google_refresh" && errors.Is(err, engine.ErrSourceAssignedElsewhere) {
				continue
			}
			if err != nil {
				return "", err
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

func (s *Server) saveCalendarGoogleConfig(account string, params map[string]string) error {
	st := s.eng.Store()
	prefix := store.CalendarSettingsPrefix(account)
	id, key := strings.TrimSpace(params["client_id"]), strings.TrimSpace(params["client_secret"])
	if id == "" || len(id) > 400 || len(key) > 400 {
		return fmt.Errorf("проверьте параметры OAuth")
	}
	if id != st.Setting(prefix+calendarGoogleID, "") {
		if err := st.SetSecretSetting(prefix+google.CalendarRefreshKey, ""); err != nil {
			return err
		}
		if err := st.SetSetting(prefix+calendarGoogleID, id); err != nil {
			return err
		}
	}
	if key != "" {
		if err := st.SetSecretSetting(prefix+calendarGoogleSecret, key); err != nil {
			return err
		}
	}
	s.calendarPending = nil
	delete(s.calendarProviders, account)
	return nil
}

func (s *Server) syncGoogleCalendar(ctx context.Context, provider calendar.Provider, col calendar.Collection, cursor string, fullAt time.Time) (result error) {
	defer func() {
		if result != nil {
			s.agendaGoogleSync.Delete(col.Key())
			return
		}
		s.agendaGoogleSync.Store(col.Key(), time.Now())
	}()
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
	return s.eng.Store().ApplyCalendarChanges(col.Key(), changes, cursor == "", fullAt, s.agendaTargets(col.Key())...)
}

func (s *Server) googleCalendarCollections() ([]calendar.Collection, error) {
	var list []calendar.Collection
	for _, account := range s.eng.Accounts() {
		if !supportsGoogleCalendar(s.eng.MailConf(account.Name)) || !s.hasCalendarToken(account.Name) {
			continue
		}
		items, err := s.eng.Store().CalendarCollections(account.Name)
		if err != nil {
			return nil, err
		}
		list = append(list, items...)
	}
	return list, nil
}

func (s *Server) googleCalendarCollection(id string) (calendar.Collection, error) {
	list, err := s.googleCalendarCollections()
	if err != nil {
		return calendar.Collection{}, err
	}
	for _, col := range list {
		if id == col.Key() {
			return col, nil
		}
	}
	return calendar.Collection{}, fmt.Errorf("календарь не найден, обновите список календарей")
}
