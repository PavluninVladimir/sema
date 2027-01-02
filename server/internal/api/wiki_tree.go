package api

import "github.com/PavluninVladimir/sema/server/internal/store"

// Для живой Вики владельца в приложении на Mac и веб-клиенте. Исходники связанных процессов доступны только в редакторе.
type wikiWorkspace struct {
	Project   string
	Current   store.WikiPage
	Pages     []store.WikiPage
	Backlinks []string
	Diagrams  []store.WikiDiagram `json:",omitzero"`
	Processes []store.WikiProcess `json:",omitzero"`
}

func (s *Server) wikiTree(doc *Document, current store.WikiPage, editing bool) error {
	tree := doc.Wiki
	tree.Project = current.Project
	tree.Current = current
	var err error
	tree.Pages, tree.Backlinks, err = s.eng.Store().WikiTree(current)
	if err == nil && (doc.deskLive || doc.pwaLive) && current.ID != "" {
		tree.Processes, err = s.eng.Store().WikiProcesses(editing)
	}
	return err
}
