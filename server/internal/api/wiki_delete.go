package api

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func wikiDeleteButton(p store.WikiPage) Action {
	return Action{
		Action:    "desk_wiki_delete",
		Target:    fmt.Sprintf("%d~%s", p.Version, p.ID),
		Label:     "Удалить страницу",
		Style:     "destructive",
		Confirm:   fmt.Sprintf("Удалить страницу «%s» и её историю версий? Дочерние страницы останутся и поднимутся на уровень выше.", p.Title),
		ConfirmOK: "Удалить страницу",
	}
}

func (s *Server) deleteWiki(req actionRequest) (string, error) {
	if req.Action != "desk_wiki_delete" || !(req.desk || req.pwa) {
		return "", errUnhandled
	}
	if req.Params["confirmed"] != "true" {
		return "", errors.New("Подтвердите удаление страницы.")
	}
	rawVersion, id, _ := strings.Cut(req.Target, "~")
	version, err := strconv.ParseInt(rawVersion, 10, 64)
	if err != nil || version < 1 || id == "" {
		return "", store.ErrWikiConflict
	}
	base, project, _ := strings.Cut(req.Screen, "@")
	pageProject := project
	if base != wikiScreen {
		deskCreatedHere := req.desk && (base == wikiScreen+":new" || strings.HasPrefix(base, wikiScreen+":new:"))
		if base != wikiScreen+":view:"+id && base != wikiScreen+":edit:"+id && !deskCreatedHere {
			return "", errors.New("Откройте страницу или список страниц Вики.")
		}
		// После автосохранения проект мог измениться, а адрес статьи ещё старый.
		pageProject = ""
	}
	if err := s.eng.Store().DeleteWikiPage(id, version, pageProject); err != nil {
		return "", err
	}
	return wikiScreen + wikiScope(project), nil
}
