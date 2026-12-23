package api

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
	"github.com/PavluninVladimir/sema/server/internal/web"
)

func workspaceSettingsResult(w http.ResponseWriter, data any, err error) {
	switch {
	case err == nil:
		writeJSON(w, map[string]any{"schema": 1, "items": data})
	case errors.Is(err, store.ErrWorkspaceAccess):
		workspaceDenied(w)
	case errors.Is(err, store.ErrSettingsFormat):
		http.Error(w, store.ErrSettingsFormat.Error(), 400)
	case errors.Is(err, store.ErrSettingsStale):
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusConflict)
		writeJSON(w, map[string]any{"schema": 1, "conflicts": data, "error": err.Error()})
	default:
		http.Error(w, "Не удалось обработать настройки. Перечитайте форму и повторите.", 500)
	}
}

func (s *Server) workspaceSettings(w http.ResponseWriter, r *http.Request) {
	token := s.workspaceToken(w, r)
	if token == nil {
		workspaceDenied(w)
		return
	}
	st := s.eng.Store()
	space := r.PathValue("space")
	known := r.Header.Get("If-None-Match")
	var changed <-chan struct{}
	var timeout <-chan time.Time
	if known != "" && r.Method == http.MethodGet && r.URL.Query().Get("wait") == "1" {
		ls := s.eng.LiveSettings()
		who := fmt.Sprintf("workspace:%d", token.ID)
		if !s.live.take(who, ls.PerSession) {
			http.Error(w, "Слишком много подключений. Закройте лишнее окно и повторите.", http.StatusTooManyRequests)
			return
		}
		defer s.live.release(who)
		timer := time.NewTimer(time.Duration(ls.PollS) * time.Second)
		defer timer.Stop()
		timeout = timer.C
		// Подписка до чтения исключает потерю записи между снимком и ожиданием.
		changed = st.WorkspaceSettingsChanged()
	}
	for {
		// Членство проверяется заново после сигнала и по истечении времени.
		var fields []store.WorkspaceSetting
		var err error
		if r.URL.Query().Get("scope") == "member" {
			var order store.WorkspaceSetting
			_, order, err = s.eng.WorkspaceModelCatalog(token, space, nil, false)
			fields = []store.WorkspaceSetting{order}
		} else {
			fields, err = st.WorkspaceSettings(token, space)
		}
		if err != nil {
			workspaceSettingsResult(w, nil, err)
			return
		}
		body, err := json.Marshal(map[string]any{"schema": 1, "items": fields})
		if err != nil {
			workspaceSettingsResult(w, nil, err)
			return
		}
		hash := sha256.New()
		hash.Write([]byte(space))
		hash.Write(body)
		tag := fmt.Sprintf(`W/"%x"`, hash.Sum(nil))
		if tag != known {
			w.Header().Set("ETag", tag)
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			web.WriteMaybeGzip(w, r, body)
			return
		}
		if changed == nil {
			w.Header().Set("ETag", tag)
			w.WriteHeader(http.StatusNotModified)
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-timeout:
		case <-changed:
		}
		changed = nil
	}
}

func (s *Server) workspaceSettingsChange(w http.ResponseWriter, r *http.Request) {
	t := s.workspaceToken(w, r)
	if t == nil {
		workspaceDenied(w)
		return
	}
	var form store.WorkspaceForm
	if !workspaceInput(w, r, &form) {
		return
	}
	if form.Scope == "member" {
		models, order, err := s.eng.WorkspaceModelCatalog(t, r.PathValue("space"), &form, r.Method == http.MethodPost)
		// Отдаём список из той же проверки, что и порядок. При смене адреса
		// или доверия к модели ревизия выдачи может остаться прежней.
		if err == nil && r.URL.Query().Get("include") == "models" {
			writeJSON(w, map[string]any{"schema": 1, "items": []store.WorkspaceSetting{order}, "models": models})
			return
		}
		workspaceSettingsResult(w, []store.WorkspaceSetting{order}, err)
		return
	}
	fields, err := s.eng.Store().ApplyWorkspaceForm(t, r.PathValue("space"), form, r.Method == http.MethodPost)
	workspaceSettingsResult(w, fields, err)
}
func (s *Server) workspaceSettingsHistory(w http.ResponseWriter, r *http.Request) {
	rows, err := s.eng.Store().WorkspaceSettingHistory(s.workspaceToken(w, r), r.PathValue("space"), r.URL.Query().Get("key"))
	workspaceSettingsResult(w, rows, err)
}
