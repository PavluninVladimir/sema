package api

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func (s *Server) shareAction(r actionRequest, op string) (string, error) {
	if !r.owner && !r.desk {
		return "", store.ErrWorkAccess
	}
	st := s.eng.Store()
	switch op {
	case "withdraw":
		remains, e := st.RevokeWork(r.Target)
		if remains {
			return hub + "retained", e
		}
		return hub + "withdrawn", e
	case "confirm":
		token, digest, ok := strings.Cut(r.Target, "~")
		var offer store.WorkOffer
		if !ok || parseWorkToken(token, &offer) != nil {
			return "", store.ErrWorkAccess
		}
		return hub + "access", st.ConfirmWork(offer, digest, truthy(r.Params["everyone"]))
	}
	p := r.Params
	day, e := time.ParseInLocation(time.DateOnly, p["until"], time.Local)
	if e != nil {
		return "", errors.New("Укажите последний день доступа.")
	}
	kind, id, _ := strings.Cut(r.Target, ":")
	m := store.WorkMaterial{Kind: kind, ID: id}
	if kind == "fragment" {
		page, e := st.WikiPage(id)
		if e != nil {
			return "", e
		}
		fragment := p["fragment"]
		at := strings.Index(page.Body, fragment)
		if fragment == "" || at < 0 {
			return "", errors.New("Вставьте точный фрагмент страницы.")
		}
		m.Start = len([]rune(page.Body[:at]))
		m.End = m.Start + len([]rune(fragment))
	}
	o := store.WorkOffer{RequestID: rand.Text(), Group: p["group"], All: truthy(p["all"]), Until: day.AddDate(0, 0, 1).Unix(), Materials: []store.WorkMaterial{m}}
	members, e := st.WorkMembers()
	if e != nil {
		return "", e
	}
	for _, member := range members {
		if member.Group == o.Group && truthy(p["peer"+member.Peer]) {
			o.Peers = append(o.Peers, member.Peer)
		}
	}
	if kind == "project" || kind == "dates" {
		if !truthy(p["entire"]) {
			o.Materials = nil
			for _, done := range []bool{false, true} {
				tasks, e := st.PersonalTasks(done)
				if e != nil {
					return "", e
				}
				for _, t := range tasks {
					if t.Project == id && truthy(p["task"+t.ID]) {
						k := "task"
						if kind == "dates" {
							k = "date"
						}
						o.Materials = append(o.Materials, store.WorkMaterial{Kind: k, ID: t.ID})
					}
				}
			}
			if kind == "project" {
				pages, e := st.WikiPages(id, "")
				if e != nil {
					return "", e
				}
				for _, page := range pages {
					if truthy(p["page"+page.ID]) {
						o.Materials = append(o.Materials, store.WorkMaterial{Kind: "page", ID: page.ID})
					}
				}
			}
		}
	}
	_, digest, e := st.PreviewWork(o)
	if e != nil {
		return "", e
	}
	return hub + "review:" + workToken(o) + "~" + digest, nil
}
func showProjection(doc *Document, v store.WorkView, member string) {
	if member != "" {
		doc.Components = append(doc.Components, Component{Type: "text", Text: member})
	}
	if v.Title != "" {
		workRow(doc, v.Title, strings.Trim(v.Status+" · "+v.Due, " · "))
	}
	if v.Body != "" {
		doc.Components = append(doc.Components, Component{Type: "text", Text: v.Body})
	}
}
func (s *Server) sharePage(doc *Document, mode, arg, project string) error {
	st := s.eng.Store()
	doc.Heading = "Доступ"
	doc.Storable = false
	switch mode {
	case "share":
		kind, id, _ := strings.Cut(arg, ":")
		members, e := st.WorkMembers()
		if e != nil {
			return e
		}
		if len(members) == 0 {
			workRow(doc, "Нет подтверждённых подключений", "Подключите узел Сёмы и подтвердите отпечатки с обеих сторон.")
			return nil
		}
		groups := pick("group", "Пространство", members[0].Group)
		last := ""
		for _, m := range members {
			if last != m.Group {
				groups.Options = append(groups.Options, m.Group)
				last = m.Group
			}
		}
		form := workForm("sharing", "Только чтение", "knowledge_preview", arg, "Проверить состав", groups, Field{Type: "date", Name: "until", Label: "До конца дня включительно", Value: time.Now().Format(time.DateOnly)}, Field{Type: "toggle", Name: "all", Label: "Все действующие участники пространства"})
		seen := map[string]bool{}
		for _, m := range members {
			if !seen[m.Peer] {
				seen[m.Peer] = true
				form.Fields = append(form.Fields, Field{Type: "toggle", Name: "peer" + m.Peer, Label: m.Agent + " · " + m.Peer})
			}
		}
		if kind == "fragment" {
			form.Fields = append(form.Fields, Field{Type: "textarea", Name: "fragment", Label: "Точный фрагмент страницы"})
		}
		if kind == "project" || kind == "dates" {
			form.Fields = append(form.Fields, Field{Type: "toggle", Name: "entire", Label: "Весь текущий состав"})
			for _, done := range []bool{false, true} {
				tasks, e := st.PersonalTasks(done)
				if e != nil {
					return e
				}
				for _, t := range tasks {
					if t.Project == id && (kind != "dates" || t.Due != "") {
						form.Fields = append(form.Fields, Field{Type: "toggle", Name: "task" + t.ID, Label: t.Title + " · " + t.Due})
					}
				}
			}
			if kind == "project" {
				pages, e := st.WikiPages(id, "")
				if e != nil {
					return e
				}
				for _, page := range pages {
					form.Fields = append(form.Fields, Field{Type: "toggle", Name: "page" + page.ID, Label: "Вики · " + page.Title})
				}
			}
		}
		doc.Components = append(doc.Components, form)
		return nil
	case "review":
		token, digest, _ := strings.Cut(arg, "~")
		var o store.WorkOffer
		if parseWorkToken(token, &o) != nil {
			return store.ErrWorkAccess
		}
		list, current, e := st.PreviewWork(o)
		if e != nil || current != digest {
			return store.ErrWorkAccess
		}
		doc.Heading = "Что увидят получатели"
		doc.Subheading = "Доступ до " + time.Unix(o.Until, 0).Format(time.RFC3339)
		for _, g := range list {
			showProjection(doc, g.View, g.Member.Agent+" · "+g.Member.Peer)
		}
		form := workForm("confirm-share", "Отзыв остановит дальнейшее чтение. Внешние копии могут сохраниться.", "knowledge_confirm", arg, "Открыть доступ")
		if o.All {
			form.Fields = []Field{{Type: "toggle", Name: "everyone", Label: "Подтверждаю выдачу всем перечисленным получателям"}}
		}
		doc.Components = append(doc.Components, form)
		return nil
	case "audit":
		doc.Heading = "Журнал доступа"
		events, e := st.WorkAudit()
		if e != nil {
			return e
		}
		labels := map[string]string{"grant": "Выдано", "read": "Чтение", "revoke": "Отозвано", "expired": "Истёк срок", "denied": "Отказ"}
		for _, v := range events {
			workRow(doc, labels[v.Event]+" · "+time.Unix(v.Stamp, 0).Format("02.01.2006 15:04:05"), v.Peer+" · "+v.Grant)
		}
		if len(events) == 0 {
			workRow(doc, "Нет событий доступа", "")
		}
		return nil
	case "shared":
		return s.commonCalendar(doc, arg)
	case "incoming":
		doc.Heading = "Входящие материалы"
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		views, e := s.eng.Federation().SharedWork(ctx, arg)
		if e != nil {
			workRow(doc, "Источник недоступен", "Повторите проверку позже.")
			return nil
		}
		for _, v := range views {
			showProjection(doc, v, "")
		}
		if len(views) == 0 {
			workRow(doc, "Нет доступных материалов", "")
		}
		return nil
	case "retained":
		doc.Subheading = "Разрешение отозвано. Доступ сохраняется по другому основанию."
	case "withdrawn":
		doc.Subheading = "Разрешение отозвано."
	}
	peers, e := s.eng.Federation().Peers()
	if e != nil {
		return e
	}
	workButtons(doc, workGo(hub+"shared", "Общий календарь"), workGo(hub+"audit", "Журнал доступа"))
	workRow(doc, "Общий календарь и входящие материалы", "Выберите источник для проверки доступа.")
	for _, p := range peers {
		if p.Active() {
			workButtons(doc, workGo(hub+"incoming:"+p.ID, p.Agent+" · "+p.ID), workGo(hub+"shared:"+p.ID, "Календарь"))
		}
	}
	grants, e := st.WorkGrants()
	if e != nil {
		return e
	}
	for _, g := range grants {
		if g.State == "revoked" {
			continue
		}
		m := g.Material
		if project != "" {
			if m.Kind == "task" || m.Kind == "date" {
				t, e := st.PersonalTask(m.ID)
				if e != nil || t.Project != project {
					continue
				}
			} else {
				p, e := st.WikiPage(m.ID)
				if e != nil || p.Project != project {
					continue
				}
			}
		}
		label := map[string]string{"active": "Действует", "expired": "Истёк срок", "denied": "Нет членства", "changed": "Источник изменён. Опубликуйте заново."}[g.State]
		action := workButton("Отозвать", "withdraw", g.ID)
		action.Confirm = "Отозвать разрешение?"
		workRow(doc, label, fmt.Sprintf("%s · %s · до %s", g.Member.Peer, m.Kind, time.Unix(g.Until, 0).Format(time.RFC3339)), action, workGo(hub+"share:"+m.Kind+":"+m.ID, "Выдать заново"))
		if g.State == "active" {
			showProjection(doc, g.View, "")
		}
	}
	if len(grants) == 0 {
		workRow(doc, "Нет выданных разрешений", strconv.Itoa(len(peers))+" подключений")
	}
	return nil
}

func (s *Server) commonCalendar(doc *Document, source string) error {
	doc.Heading = "Общий календарь"
	fed := s.eng.Federation()
	peers, e := fed.Peers()
	if e != nil {
		return e
	}
	var events []store.WorkView
	if source == "" {
		grants, e := s.eng.Store().WorkGrants()
		if e != nil {
			return e
		}
		seen := map[string]bool{}
		for _, g := range grants {
			if g.State == "active" && g.Material.Kind == "date" && !seen[g.Material.ID] {
				seen[g.Material.ID] = true
				events = append(events, g.View)
			}
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	for _, p := range peers {
		if !p.Active() || source != "" && p.ID != source {
			continue
		}
		views, e := fed.SharedDates(ctx, p.ID)
		if e != nil {
			workRow(doc, "Источник недоступен", "Не удалось проверить разрешения.")
			continue
		}
		for _, v := range views {
			if v.Kind == "date" {
				events = append(events, v)
			}
		}
	}
	sort.SliceStable(events, func(i, j int) bool { return events[i].Due < events[j].Due })
	for _, v := range events {
		workRow(doc, v.Title, v.Due)
	}
	if len(events) == 0 {
		workRow(doc, "Нет опубликованных сроков", "")
	}
	return nil
}

func (s *Server) workspaceReadWork(w http.ResponseWriter, r *http.Request) {
	views, e := s.eng.Store().WorkspaceWork(s.workspaceToken(w, r), r.PathValue("space"), r.URL.Query().Get("dates") == "1")
	if e != nil {
		workspaceDenied(w)
		return
	}
	writeJSON(w, views)
}
