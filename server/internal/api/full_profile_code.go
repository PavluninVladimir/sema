package api

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/PavluninVladimir/sema/server/internal/auth"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

const fullProfileCodePath = "/api/desk/full-profile/code"

func (s *Server) handleFullProfileCode(w http.ResponseWriter, r *http.Request) {
	if s.auth.Identify(r).Kind != "desk" || auth.ProfilePeer(r) != "" || !s.eng.Store().IsSourceDesk() {
		http.Error(w, "Маршрут доступен только локальному приложению на Mac.", http.StatusForbidden)
		return
	}
	var req struct {
		Root string `json:"root"`
		File string `json:"file"`
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<10))
	if err != nil || store.Strict(raw, &req, 4) != nil || req.Root == "" {
		http.Error(w, "Укажите привязанную папку.", http.StatusBadRequest)
		return
	}
	data, err := s.eng.ReadFullProfileCode(req.Root, req.File)
	if err != nil {
		http.Error(w, "Сохранённая копия кода недоступна.", http.StatusNotFound)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if req.File != "" {
		writeJSON(w, string(data))
		return
	}
	if !json.Valid(data) {
		http.Error(w, "Граф копии повреждён.", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(data)
}
