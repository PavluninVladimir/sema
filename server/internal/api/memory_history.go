package api

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

const memoryHistoryPrefix = "memory:history:"
const memoryHistorySessions = "memory:sessions"
const memoryHistoryOlder = memoryHistoryPrefix + "list:"

func (s *Server) memoryHistoryRows(ctx context.Context, doc *Document, limit int, before int64) error {
	st := s.eng.Store()
	if limit <= 0 || limit == defaultRows || limit > 100 {
		limit = 50
	}
	list, err := st.MemoryHistorySessionsBefore(ctx, before, limit+1)
	if err != nil {
		return err
	}
	pending, err := st.MemoryHistoryPending(ctx)
	if err != nil {
		return err
	}
	if before == 0 && len(pending) > 0 {
		group := Component{Type: "section", Title: "Подтверждение импорта истории"}
		for _, p := range pending {
			group.Children = append(group.Children, Component{Type: "row", Title: p.Agent + " · " + p.Device,
				Subtitle: p.Path, Caption: p.Area, Actions: []Action{{Action: "memory_history_approve",
					Target: strconv.FormatInt(p.ID, 10), Label: "Разрешить импорт",
					Confirm: "Разрешить импорт истории для этого агента и папки? Правила остальных папок сохранятся.", ConfirmOK: "Разрешить"}}})
		}
		doc.Components = append(doc.Components, group)
	}
	if len(list) > 0 {
		more := len(list) > limit
		if more {
			list = list[:limit]
		}
		group := Component{Type: "section", Title: "История Codex и Pi"}
		for _, h := range list {
			label := h.Agent
			if label == "pi" {
				label = "Pi"
			}
			group.Children = append(group.Children, Component{Type: "row", Title: label + " · " + h.Device,
				Subtitle: h.Path, Caption: h.Area + " · " + whenText(h.Updated),
				Actions: []Action{{Action: "$goto", Target: memoryHistoryPrefix + strconv.FormatInt(h.ID, 10), Label: "Открыть историю"}}})
		}
		doc.Components = append(doc.Components, group)
		if more {
			doc.Components = append(doc.Components, Component{Type: "button", Actions: []Action{
				{Action: "$goto", Target: memoryHistoryOlder + strconv.FormatInt(list[len(list)-1].ID, 10), Label: "Показать более ранние сессии"}}})
		}
	}
	return nil
}

func (s *Server) buildMemoryHistory(ctx context.Context, doc *Document, allowed bool, screen, query string) error {
	memoryTabs(doc, "sessions", "")
	doc.Heading = "История сессии"
	doc.ToolbarActions = []Action{{Action: "$goto", Target: memoryHistorySessions, Label: "‹ Сессии"}}
	if !allowed {
		doc.Subheading = "Откройте Память напрямую на главной Сёме под учётной записью владельца."
		return nil
	}
	if older, ok := strings.CutPrefix(screen, memoryHistoryOlder); ok {
		before, err := strconv.ParseInt(older, 10, 64)
		if err != nil || before < 1 {
			return store.ErrMemoryHistoryAccess
		}
		doc.Heading = "История Codex и Pi"
		return s.memoryHistoryRows(ctx, doc, 50, before)
	}
	ref := strings.TrimPrefix(screen, memoryHistoryPrefix)
	idText, sourceText, hasSource := strings.Cut(ref, ":source:")
	idText, reviewText, hasReview := strings.Cut(idText, ":review:")
	idText, beforeText, _ := strings.Cut(idText, ":before:")
	id, err := strconv.ParseInt(idText, 10, 64)
	if err != nil || id < 1 {
		return store.ErrMemoryHistoryAccess
	}
	var before int64
	if beforeText != "" {
		before, err = strconv.ParseInt(beforeText, 10, 64)
		if err != nil || before < 1 {
			return store.ErrMemoryHistoryAccess
		}
	}
	st := s.eng.Store()
	h, err := st.MemoryHistorySession(ctx, id)
	if err != nil {
		return store.ErrMemoryHistoryAccess
	}
	doc.Storable = false
	doc.Layout = "wide"
	doc.Subheading = h.Device + " · " + h.Path + " · " + h.Area
	doc.ToolbarActions = append(doc.ToolbarActions, Action{Action: "memory_history_delete", Target: idText, Label: "Удалить историю",
		Confirm: "Удалить историю этой сессии? Повторный автоматический импорт этой сессии будет заблокирован.", ConfirmOK: "Удалить"})
	granted, err := st.MemoryHistoryGranted(ctx, h.MemoryHistoryScope)
	if err != nil {
		return err
	}
	if !granted {
		doc.Components = append(doc.Components, Component{Type: "row", Title: "Доступ к содержимому истории сейчас не выдан"})
		return nil
	}
	if hasReview {
		cursor, err := strconv.ParseInt(reviewText, 10, 64)
		if err != nil || cursor < 1 {
			return store.ErrMemoryHistoryAccess
		}
		doc.Heading = "Более ранние выводы"
		doc.ToolbarActions = []Action{{Action: "$goto", Target: memoryHistoryPrefix + idText, Label: "‹ К истории сессии"}}
		return s.appendHistoryReview(ctx, doc, h, cursor)
	}
	if hasSource {
		number, err := strconv.ParseInt(sourceText, 10, 64)
		if err != nil || number < 1 {
			return store.ErrMemoryHistoryAccess
		}
		message, err := st.MemoryHistoryMessage(ctx, h, number)
		if err != nil || !s.eng.MemoryHistoryTextVisible(message.Text) {
			return store.ErrMemoryHistoryAccess
		}
		doc.ToolbarActions = []Action{{Action: "$goto", Target: memoryHistoryPrefix + idText, Label: "‹ К истории сессии"}}
		doc.Components = append(doc.Components, Component{Type: "section", Title: "Исходное сообщение",
			Children: []Component{memoryHistoryMessageRow(message)}})
		return nil
	}
	doc.ToolbarActions = append(doc.ToolbarActions, Action{Action: "memory_history_review", Target: idText, Label: "Подготовить сводку и выводы"})
	if query == "" && before == 0 {
		if err := s.appendHistoryReview(ctx, doc, h, 0); err != nil {
			return err
		}
	}
	doc.SearchHint = "Поиск по истории этой сессии"
	doc.ownSearch = true
	if len(query) > 256 {
		return fmt.Errorf("поисковый запрос слишком длинный")
	}
	const page = 20
	messages, err := st.MemoryHistorySearch(ctx, h, query, before, page+1)
	if err != nil {
		return err
	}
	more := len(messages) > page
	if more {
		messages = messages[:page]
	}
	section := Component{Type: "section", Title: "Сообщения и действия"}
	if len(messages) == 0 {
		section.Children = append(section.Children, Component{Type: "row", Title: "Сообщения не найдены"})
	}
	var next int64
	if more {
		next = messages[len(messages)-1].Number
	}
	slices.Reverse(messages)
	for _, m := range messages {
		if s.eng.MemoryHistoryTextVisible(m.Text) {
			section.Children = append(section.Children, memoryHistoryMessageRow(m))
		}
	}
	doc.Components = append(doc.Components, section)
	if next != 0 && query == "" {
		doc.Components = append(doc.Components, Component{Type: "button", Actions: []Action{
			{Action: "$goto", Target: fmt.Sprintf("%s%d:before:%d", memoryHistoryPrefix, id, next), Label: "Более ранние сообщения"}}})
	}
	return nil
}

func memoryHistoryMessageRow(m store.MemoryHistoryMessage) Component {
	label := map[string]string{"user": "Пользователь", "assistant": "Агент", "action": "Действие"}[m.Role]
	return Component{Type: "row", ID: fmt.Sprintf("history-message-%d", m.Number), Title: label, Detail: m.Text, Caption: whenText(m.At), Layout: "wide", Expanded: true}
}

func (s *Server) appendHistoryReview(ctx context.Context, doc *Document, h store.MemoryHistorySession, before int64) error {
	const page = 30
	candidates, err := s.eng.Store().MemoryHistoryCandidatesBefore(ctx, h, before, page+1)
	if err != nil {
		return err
	}
	if len(candidates) == 0 {
		return nil
	}
	var next int64
	if len(candidates) > page {
		candidates = candidates[:page]
		next = candidates[len(candidates)-1].ID
	}
	doc.Components = append(doc.Components, s.historyReviewSection(h.ID, candidates))
	if next > 0 {
		doc.Components = append(doc.Components, Component{Type: "button", Actions: []Action{
			{Action: "$goto", Target: fmt.Sprintf("%s%d:review:%d", memoryHistoryPrefix, h.ID, next), Label: "Показать более ранние выводы"},
		}})
	}
	return nil
}

func (s *Server) historyReviewSection(id int64, candidates []store.MemoryHistoryCandidate) Component {
	group := Component{Type: "section", Title: "Сводка и выводы по истории"}
	for _, p := range candidates {
		if !s.eng.MemoryHistoryTextVisible(p.Text) {
			continue
		}
		kind := map[string]string{"crystal": "Кристалл · часть сессии", "fact": "Факт", "lesson": "Урок", "excerpt": "Выдержки без локальной модели"}[p.Kind]
		status := "Ждёт подтверждения"
		if p.Approved {
			status = "Подтверждено"
			if p.MemoryID > 0 {
				status += " · запись сохранена в Памяти"
			}
		}
		row := Component{Type: "row", Title: kind, Subtitle: p.Text, Caption: status, Layout: "wide"}
		for i, number := range p.Sources {
			row.Actions = append(row.Actions, Action{Action: "$goto", Target: fmt.Sprintf("%s%d:source:%d", memoryHistoryPrefix, id, number), Label: fmt.Sprintf("Источник %d", i+1)})
		}
		if p.MemoryID > 0 {
			row.Actions = append(row.Actions, Action{Action: "$goto", Target: fmt.Sprintf("memory:rec:%d", p.MemoryID), Label: "Открыть запись памяти"})
		}
		if !p.Approved {
			row.Actions = append(row.Actions, Action{Action: "memory_history_accept", Target: fmt.Sprintf("%d:%d", id, p.ID), Label: "Подтвердить", Confirm: "Подтвердить этот вывод? Факты, уроки и кристаллы появятся в выдаче области памяти согласно её разрешениям.", ConfirmOK: "Подтвердить"})
		}
		if !p.Approved {
			row.Actions = append(row.Actions, Action{Action: "memory_history_reject", Target: fmt.Sprintf("%d:%d", id, p.ID), Label: "Убрать из разбора"})
		}
		group.Children = append(group.Children, row)
	}
	return group
}

func isMemoryHistoryAction(action string) bool { return strings.HasPrefix(action, "memory_history_") }

func (s *Server) memoryHistoryActions(req actionRequest) (string, error) {
	if !isMemoryHistoryAction(req.Action) {
		return "", errUnhandled
	}
	if !req.history || req.ctx == nil {
		return "", store.ErrMemoryHistoryAccess
	}
	idText, candidateText, _ := strings.Cut(req.Target, ":")
	id, err := strconv.ParseInt(idText, 10, 64)
	if err != nil || id < 1 {
		return "", store.ErrMemoryHistoryAccess
	}
	switch req.Action {
	case "memory_history_approve":
		return memoryHistorySessions, s.eng.Store().ApproveMemoryHistory(req.ctx, id)
	case "memory_history_review":
		_, err := s.eng.ReviewMemoryHistory(req.ctx, id)
		return memoryHistoryPrefix + idText, err
	case "memory_history_accept", "memory_history_reject":
		h, err := s.eng.Store().MemoryHistorySession(req.ctx, id)
		if err != nil {
			return "", store.ErrMemoryHistoryAccess
		}
		candidate, err := strconv.ParseInt(candidateText, 10, 64)
		if err != nil || candidate < 1 {
			return "", store.ErrMemoryHistoryAccess
		}
		p, err := s.eng.Store().MemoryHistoryCandidate(req.ctx, h, candidate)
		if err != nil || !s.eng.MemoryHistoryTextVisible(p.Text) {
			return "", store.ErrMemoryHistoryAccess
		}
		return memoryHistoryPrefix + idText, s.eng.Store().SetMemoryHistoryCandidate(req.ctx, h, p, req.Action == "memory_history_accept")
	case "memory_history_delete":
		return memoryHistorySessions, s.eng.Store().DeleteMemoryHistory(req.ctx, id)
	default:
		return "", errUnhandled
	}
}
