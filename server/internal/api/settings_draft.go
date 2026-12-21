package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

const revisionPrefix = "_rev."

// Только формы, в которых все параметры — простые числа без дополнительных
// действий. Ключ приходит из таблицы команды. Клиент передаёт лишь имя поля.
func draftNumber(key string) bool {
	switch key {
	case "chats.command_ttl_h", "chats.nudge_after_min", "chats.nudge_max",
		"ui.poll_s", "ui.poll_live_s", "ui.live_ms", "ui.ws_per_session":
		return true
	}
	return false
}

type fieldConflict struct {
	Name     string `json:"name"`
	Label    string `json:"label"`
	Revision string `json:"revision"`
	Value    string `json:"value"`
}
type draftConflicts []fieldConflict

func (draftConflicts) Error() string {
	return "Настройки изменились в другом окне."
}

func draftReply(w http.ResponseWriter, err error) bool {
	var conflict draftConflicts
	status := http.StatusConflict
	if !errors.As(err, &conflict) {
		if !errors.Is(err, store.ErrSettingsFormat) {
			return false
		}
		status = http.StatusUnprocessableEntity
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"ок": false, "ошибка": err.Error(), "conflicts": conflict})
	return true
}

func hasRevision(params map[string]string) bool {
	for name := range params {
		if strings.HasPrefix(name, revisionPrefix) {
			return true
		}
	}
	return false
}

func (s *Server) saveDraftNumbers(req actionRequest, list []settingParam) error {
	var edits []store.SettingNumber
	names := make(map[string]settingParam)
	for _, p := range list {
		raw, present := req.Params[p.Param]
		rev, versioned := req.Params[revisionPrefix+p.Param]
		if !present && !versioned {
			continue
		}
		version, err := strconv.ParseInt(rev, 10, 64)
		if !draftNumber(p.Key) || !present || err != nil || version < 0 {
			return store.ErrSettingsFormat
		}
		names[p.Key] = p
		edits = append(edits, store.SettingNumber{Key: p.Key, Value: raw, Revision: version})
	}
	if len(edits) == 0 {
		return store.ErrSettingsFormat
	}
	for param := range req.Params {
		if param == "toggles" {
			continue
		}
		name := strings.TrimPrefix(param, revisionPrefix)
		found := false
		for _, p := range names {
			if p.Param == name {
				found = true
				break
			}
		}
		if !found {
			return store.ErrSettingsFormat
		}
	}
	stale, err := s.eng.Store().SaveSettingNumbers(edits)
	if !errors.Is(err, store.ErrSettingsStale) {
		return err
	}
	conflict := draftConflicts{}
	for _, v := range stale {
		p := names[v.Key]
		conflict = append(conflict, fieldConflict{Name: p.Param, Label: p.What, Revision: strconv.FormatInt(v.Revision, 10), Value: v.Value})
	}
	return conflict
}
