package api

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/PavluninVladimir/sema/server/internal/auth"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

const openSpecTaskPath = "/api/tasks/openspec"

type openSpecTaskRequest struct {
	Project   string `json:"project"`
	Key       string `json:"key"`
	Operation string `json:"operation"`
	Title     string `json:"title,omitempty"`
}

func readOpenSpecTask(r io.Reader) (req openSpecTaskRequest, ok bool) {
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	if dec.Decode(&req) != nil || dec.Decode(new(any)) != io.EOF {
		return req, false
	}
	if len(req.Project) < 1 || len(req.Project) > 160 || strings.ContainsAny(req.Project, " /\\\x00\r\n\t@") {
		return req, false
	}
	req.Title = strings.TrimSpace(req.Title)
	switch req.Operation {
	case "link":
		if req.Title == "" || utf8.RuneCountInString(req.Title) > 160 || strings.ContainsAny(req.Title, "\x00\r\n") {
			return req, false
		}
	case "finish":
		if req.Title != "" {
			return req, false
		}
	default:
		return req, false
	}
	_, err := hex.DecodeString(req.Key)
	return req, err == nil && len(req.Key) == 64 && req.Key == strings.ToLower(req.Key)
}

func (s *Server) handleOpenSpecTask(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	fail := func(status int, msg string) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
	}
	w.Header().Set("Content-Type", "application/json")
	identity := s.auth.Identify(r).Kind
	if crossSite(r) || r.Header.Get("X-Sema-Layout") != "desk" ||
		identity != "desk" {
		fail(http.StatusForbidden, "Утверждать пункты замысла может владелец в приложении «Сёма на Mac».")
		return
	}
	if auth.ProfilePeer(r) == "" && s.eng.SelectedProfilePeer() != "" {
		fail(http.StatusConflict, "Управляющий узел недоступен.")
		return
	}
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if media != "application/json" {
		fail(http.StatusUnsupportedMediaType, "Ожидался JSON.")
		return
	}
	req, ok := readOpenSpecTask(http.MaxBytesReader(w, r.Body, 4096))
	if !ok {
		fail(http.StatusBadRequest, "Проверьте проект и идентификатор связанного пункта замысла.")
		return
	}
	st := s.eng.Store()
	// Идентификатор сохраняет связь при повторной доставке и переносе профиля.
	// Сервер получает только проект и отпечаток, видимый путь остаётся на Mac.
	id := "openspec-" + req.Key
	task := store.PersonalTask{
		ID: id, Project: req.Project,
		Title:   req.Title,
		Details: "Связанный пункт доступен на вкладке «Замысел» в приложении «Сёма на Mac».",
	}
	var err error
	if req.Operation == "finish" {
		task, err = st.PersonalTask(id)
		if err == nil && task.Project != req.Project {
			err = store.ErrPersonalTaskChanged
		}
		if err == nil && !task.Done {
			task.Done = true
			err = st.SavePersonalTask(task)
		}
	} else {
		err = st.SavePersonalTask(task)
	}
	if errors.Is(err, store.ErrPersonalTaskChanged) {
		existing, lookup := st.PersonalTask(id)
		if lookup == nil && existing.Project == req.Project && (req.Operation != "finish" || existing.Done) {
			err = nil
		}
	}
	if err != nil {
		fail(http.StatusConflict, "Не удалось связать пункт замысла с задачей в выбранном проекте.")
		return
	}
	writeJSON(w, map[string]string{"id": id})
}
