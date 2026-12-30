package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func (s *Server) handleWikiPropertyBatch(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.pwaOwner(w, r) || !pwaWrite(w, r) {
		return
	}
	var req store.WikiTypeRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&req) != nil || decoder.Decode(new(any)) != io.EOF {
		http.Error(w, "Проверьте запрос.", http.StatusBadRequest)
		return
	}
	result, err := s.eng.Store().WikiPropertyBatch(req)
	switch {
	case errors.Is(err, store.ErrWikiTypeInvalid):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case errors.Is(err, store.ErrWikiTypeStale):
		http.Error(w, err.Error(), http.StatusConflict)
	case err != nil:
		http.Error(w, "Не удалось изменить свойства. Обновите список страниц.", http.StatusInternalServerError)
	default:
		writeJSON(w, result)
	}
}
