package api

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/auth"
	"github.com/PavluninVladimir/sema/server/internal/journal"
	"github.com/PavluninVladimir/sema/server/internal/store"
	"github.com/PavluninVladimir/sema/server/internal/workspace"
)

func (s *Server) registerTransfer(mux *http.ServeMux) {
	const source = "/api/desk/transfer/v1/"
	mux.HandleFunc("GET "+source+"source", s.transferSource)
	mux.HandleFunc("POST "+source+"plans", s.transferPlan)
	mux.HandleFunc("POST "+source+"plans/{id}/export", s.transferExport)
	mux.HandleFunc("DELETE "+source+"plans/{id}", s.transferRevokeSource)
	const target = "/api/workspaces/v1/{space}/transfers"
	mux.HandleFunc("POST "+target, s.transferCreate)
	mux.HandleFunc("GET "+target+"/{id}", s.transferStatus)
	mux.HandleFunc("POST "+target+"/{id}/confirm", s.transferConfirm)
	mux.HandleFunc("PUT "+target+"/{id}", s.transferApply)
	mux.HandleFunc("DELETE "+target+"/{id}", s.transferCancel)
	mux.HandleFunc("POST "+target+"/{id}/rollback", s.transferRollback)
}

func transferError(w http.ResponseWriter, err error) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	status, code := http.StatusInternalServerError, "internal"
	message := "Не удалось выполнить перенос."
	switch {
	case errors.Is(err, store.ErrWorkspaceAccess):
		status, code, message = http.StatusForbidden, "access_denied", "Доступ к переносу закрыт."
	case errors.Is(err, store.ErrTransferInvalid):
		status, code, message = http.StatusBadRequest, "invalid_input", "Проверьте параметры переноса."
	case errors.Is(err, store.ErrTransferConflict):
		status, code, message = http.StatusConflict, "conflict", "Данные или версия переноса изменились."
	case errors.Is(err, store.ErrTransferExpired):
		status, code, message = http.StatusGone, "expired", "Срок переноса истёк. Подготовьте его заново."
	case errors.Is(err, store.ErrTransferLarge):
		status, code, message = http.StatusRequestEntityTooLarge, "too_large", "Выбранные данные превышают предел переноса."
	}
	w.WriteHeader(status)
	writeJSON(w, map[string]string{"error": code, "message": message})
}

func transferJSON(w http.ResponseWriter, r *http.Request, target any, limit int64) bool {
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if media != "application/json" {
		transferError(w, store.ErrTransferInvalid)
		return false
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		transferError(w, store.ErrTransferLarge)
		return false
	}
	if err != nil || store.Strict(raw, target, 8) != nil {
		transferError(w, store.ErrTransferInvalid)
		return false
	}
	return true
}

func (s *Server) transferDesk(w http.ResponseWriter, r *http.Request) bool {
	w.Header().Set("Cache-Control", "no-store")
	values := r.Header.Values("Authorization")
	if len(values) != 1 || !strings.HasPrefix(values[0], "Bearer ") ||
		!auth.IsLoopback(r) || s.auth.Identify(r).Kind != "desk" {
		transferError(w, store.ErrWorkspaceAccess)
		return false
	}
	return true
}

func (s *Server) transferToken(w http.ResponseWriter, r *http.Request) *store.APIToken {
	w.Header().Set("Cache-Control", "no-store")
	if r.TLS != nil || auth.IsLoopback(r) {
		if t := s.workspaceToken(w, r); t != nil {
			member, err := s.eng.Store().WorkspaceSelf(t)
			if err == nil && member.Workspace == r.PathValue("space") && member.Role == workspace.Owner {
				return t
			}
		}
	}
	transferError(w, store.ErrWorkspaceAccess)
	return nil
}

func (s *Server) transferPlain(text string) bool {
	return journal.Mask(text, nil) == text && s.eng.PromptClass(text) != store.ClassSecret
}

func (s *Server) transferSource(w http.ResponseWriter, r *http.Request) {
	if !s.transferDesk(w, r) {
		return
	}
	out, err := s.eng.Store().TransferSource(s.transferPlain)
	if err != nil {
		transferError(w, err)
		return
	}
	writeJSON(w, out)
}

func (s *Server) transferPlan(w http.ResponseWriter, r *http.Request) {
	if !s.transferDesk(w, r) {
		return
	}
	var in struct {
		ID          string    `json:"transfer_id"`
		Destination string    `json:"destination_workspace"`
		Sections    []string  `json:"sections"`
		Expires     time.Time `json:"expires_at"`
	}
	if !transferJSON(w, r, &in, 4096) {
		return
	}
	out, err := s.eng.Store().PrepareTransferSource(in.ID, in.Destination, in.Sections, in.Expires, s.transferPlain)
	if err != nil {
		transferError(w, err)
		return
	}
	writeJSON(w, out)
}

func (s *Server) transferExport(w http.ResponseWriter, r *http.Request) {
	if !s.transferDesk(w, r) {
		return
	}
	var in struct {
		Revision  string `json:"revision"`
		Confirmed bool   `json:"confirmed"`
	}
	if !transferJSON(w, r, &in, 4096) {
		return
	}
	if !in.Confirmed {
		transferError(w, store.ErrTransferInvalid)
		return
	}
	out, err := s.eng.Store().TransferExport(r.PathValue("id"), in.Revision, s.transferPlain)
	if err != nil {
		transferError(w, err)
		return
	}
	if s.transferDesk(w, r) {
		writeJSON(w, out)
	}
}

func (s *Server) transferRevokeSource(w http.ResponseWriter, r *http.Request) {
	if !s.transferDesk(w, r) {
		return
	}
	if err := s.eng.Store().RevokeTransferSource(r.PathValue("id")); err != nil {
		transferError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) transferCreate(w http.ResponseWriter, r *http.Request) {
	t := s.transferToken(w, r)
	if t == nil {
		return
	}
	var in struct {
		Source   string   `json:"source_workspace"`
		Sections []string `json:"sections"`
	}
	if !transferJSON(w, r, &in, 4096) {
		return
	}
	out, err := s.eng.Store().CreateTransferIntent(t, r.PathValue("space"), in.Source, in.Sections)
	if err != nil {
		transferError(w, err)
		return
	}
	writeJSON(w, out)
}

func (s *Server) transferStatus(w http.ResponseWriter, r *http.Request) {
	t := s.transferToken(w, r)
	if t == nil {
		return
	}
	out, err := s.eng.Store().TransferStatus(t, r.PathValue("space"), r.PathValue("id"))
	if err != nil {
		transferError(w, err)
		return
	}
	writeJSON(w, out)
}

func (s *Server) transferConfirm(w http.ResponseWriter, r *http.Request) {
	t := s.transferToken(w, r)
	if t == nil {
		return
	}
	var in struct {
		store.TransferVersion
		Confirmed bool `json:"confirmed"`
	}
	if !transferJSON(w, r, &in, 4096) {
		return
	}
	if !in.Confirmed {
		transferError(w, store.ErrTransferInvalid)
		return
	}
	out, err := s.eng.Store().ConfirmTransfer(t, r.PathValue("space"), r.PathValue("id"), in.TransferVersion)
	if err != nil {
		transferError(w, err)
		return
	}
	writeJSON(w, out)
}

func (s *Server) transferApply(w http.ResponseWriter, r *http.Request) {
	t := s.transferToken(w, r)
	if t == nil {
		return
	}
	var in store.TransferApplyRequest
	if !transferJSON(w, r, &in, store.TransferMaxBytes) {
		return
	}
	if !in.Confirmed {
		transferError(w, store.ErrTransferInvalid)
		return
	}
	out, err := s.eng.Store().ApplyTransfer(t, r.PathValue("space"), r.PathValue("id"), in.Bundle, s.transferPlain)
	if err != nil {
		transferError(w, err)
		return
	}
	writeJSON(w, out)
}

func (s *Server) transferCancel(w http.ResponseWriter, r *http.Request) {
	t := s.transferToken(w, r)
	if t == nil {
		return
	}
	if err := s.eng.Store().CancelTransfer(t, r.PathValue("space"), r.PathValue("id")); err != nil {
		transferError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) transferRollback(w http.ResponseWriter, r *http.Request) {
	t := s.transferToken(w, r)
	if t == nil {
		return
	}
	var in struct {
		Confirmed bool `json:"confirmed"`
	}
	if !transferJSON(w, r, &in, 4096) {
		return
	}
	if !in.Confirmed {
		transferError(w, store.ErrTransferInvalid)
		return
	}
	out, err := s.eng.Store().RollbackTransfer(t, r.PathValue("space"), r.PathValue("id"))
	if err != nil {
		transferError(w, err)
		return
	}
	writeJSON(w, out)
}
