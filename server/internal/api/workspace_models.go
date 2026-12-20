package api

import (
	"net/http"

	"github.com/PavluninVladimir/sema/server/internal/engine"
)

func (s *Server) workspaceModels(w http.ResponseWriter, r *http.Request) {
	out, order, err := s.eng.WorkspaceModelCatalog(s.workspaceToken(w, r), r.PathValue("space"), nil, false)
	if err != nil {
		workspaceDenied(w)
		return
	}
	if r.URL.Query().Get("include") == "order" {
		writeJSON(w, map[string]any{"schema": 1, "models": out, "order": order})
		return
	}
	writeJSON(w, out)
}

func (s *Server) workspacePublishModels(w http.ResponseWriter, r *http.Request) {
	var v struct {
		Account string                       `json:"account"`
		Models  []engine.WorkspaceModelOffer `json:"models"`
	}
	t := s.workspaceToken(w, r)
	if !workspaceInput(w, r, &v) {
		return
	}
	if err := s.eng.PublishWorkspaceModels(t, r.PathValue("space"), v.Account, v.Models); err != nil {
		workspaceDenied(w)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
