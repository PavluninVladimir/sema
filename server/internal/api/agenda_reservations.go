package api

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/store"
	"github.com/google/uuid"
)

var (
	agendaRetrySeconds = store.DefPositive("agenda.retry_s", 10, 1, 120)
	agendaPollSeconds  = store.DefPositive("agenda.poll_s", 300, 30, 1800)
)

type agendaReservationProvider interface {
	ApplyReservation(context.Context, calendar.Collection, calendar.Event, calendar.ReservationState, bool, func(calendar.ReservationAttempt) error) (calendar.Event, error)
}

func (s *Server) agendaBlockSource(e calendar.Event) (sourceID string, technical bool) {
	if e.ReservationKey == "" {
		return "", false
	}
	return s.eng.Store().AgendaOriginal(e.ReservationKey, e.Calendar), true
}

func (s *Server) applyAgendaBlockLocked(ctx context.Context, w store.AgendaWork) error {
	target, key, start, end, remove := w.Target, w.Key, w.Start, w.End, w.Remove
	id, err := uuid.Parse(key)
	if err != nil || id == uuid.Nil || id.String() != key || id.Version() != 4 ||
		!remove && (start.IsZero() || !end.Truncate(time.Second).After(start.Truncate(time.Second))) {
		return fmt.Errorf("некорректный резерв календаря")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// Между чтением удалённой записи и её изменением владелец мог
	// отключить направление, сменить профиль или отозвать доступ.
	authorize := func() error { return s.authorizeAgendaWrite(ctx, w) }
	st := s.eng.Store()
	desired := calendar.ReservationEvent(key, target, start.Truncate(time.Second), end.Truncate(time.Second))
	switch {
	case target == "local":
		if err := authorize(); err != nil {
			return err
		}
		return st.CacheAgendaEvent(desired, remove)
	case strings.HasPrefix(target, "google:"):
		col, err := s.googleCalendarCollection(target)
		if err != nil {
			return err
		}
		if !col.Writable || s.eng.MailboxReadOnly(col.Account) {
			return fmt.Errorf("календарь доступен только для чтения")
		}
		provider, err := s.googleCalendar(col.Account)
		if err != nil {
			return err
		}
		writer, ok := provider.(agendaReservationProvider)
		if !ok {
			return fmt.Errorf("технические записи в этом календаре недоступны")
		}
		p, err := st.AgendaPlacement(target, key)
		if err != nil {
			return err
		}
		event, err := writer.ApplyReservation(ctx, col, desired, p.ReservationState, remove, func(attempt calendar.ReservationAttempt) error {
			if err := authorize(); err != nil {
				return err
			}
			return st.RecordAgendaAttempt(target, key, attempt, false)
		})
		if err != nil {
			return err
		}
		if err := st.CacheAgendaEvent(event, remove); err != nil {
			return err
		}
		if remove {
			return nil
		}
		return st.RememberAgendaPlacement(target, key, event.RemoteID, event.RemoteVersion)
	case strings.HasPrefix(target, "ews:"):
		if err := s.eng.ApplyExchangeReservation(ctx, desired, remove, authorize); err != nil {
			return err
		}
		s.deskData.meetings.expireAccount(strings.TrimPrefix(target, "ews:"))
		return nil
	default:
		return fmt.Errorf("технические записи в этом календаре недоступны")
	}
}

func (s *Server) authorizeAgendaWrite(ctx context.Context, w store.AgendaWork) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	list, err := s.agendaCalendars()
	if err != nil {
		return err
	}
	var source, target bool
	for _, c := range list {
		source = source || c.ID == w.Source
		target = target || (c.ID == w.Target && c.Writable)
	}
	// Для предыдущего вызова последняя единица лимита могла быть
	// потрачена. Федерация проверяет право при отправке нового пакета.
	if !source || (!target && !strings.HasPrefix(w.Target, "remote:")) || !s.agendaRouteAllowed(w.Source, w.Target) {
		return fmt.Errorf("доступ к направлению резервирования изменился")
	}
	if current, err := s.eng.Store().AgendaWorkCurrent(w); err != nil || !current {
		return fmt.Errorf("состояние резерва изменилось")
	}
	return nil
}

func (s *Server) agendaTargets(source string) []string {
	var targets []string
	for _, route := range s.agendaRoutes() {
		if route.From == source && !sameAgendaCalendar(source, route.To) {
			targets = append(targets, route.To)
		}
	}
	return targets
}

func sameAgendaCalendar(a, b string) bool {
	googleID := func(key string) string {
		if rest, ok := strings.CutPrefix(key, "google:"); ok {
			_, id, _ := strings.Cut(rest, ":")
			return id
		}
		return ""
	}
	id := googleID(a)
	return a == b || id != "" && id == googleID(b)
}

func (s *Server) agendaSourceUpdate(e calendar.Event, remove bool) []store.AgendaSourceUpdate {
	if e.ReservationKey != "" {
		return nil
	}
	if strings.HasPrefix(e.Calendar, "ews:") && e.RecurringID != "" {
		return nil
	}
	targets := s.agendaTargets(e.Calendar)
	if len(targets) == 0 {
		return nil
	}
	return []store.AgendaSourceUpdate{{Event: e, Targets: targets, Remove: remove}}
}

func (s *Server) runAgendaReservations(ctx context.Context) {
	var nextPoll time.Time
	for ctx.Err() == nil {
		if time.Now().After(nextPoll) {
			s.pollAgendaSources(ctx)
			nextPoll = time.Now().Add(time.Duration(s.eng.Store().SettingInt(agendaPollSeconds)) * time.Second)
		}
		s.deliverAgendaWork(ctx)
		retry := time.NewTimer(time.Duration(s.eng.Store().SettingInt(agendaRetrySeconds)) * time.Second)
		select {
		case <-ctx.Done():
			retry.Stop()
			return
		case <-retry.C:
		}
	}
}

func (s *Server) deliverAgendaWork(ctx context.Context) {
	st := s.eng.Store()
	pending, err := st.PendingAgendaWork()
	if err != nil {
		return
	}
	for _, w := range pending {
		if ctx.Err() != nil {
			return
		}
		if s.deliverAgendaBlock(ctx, w) == nil {
			_ = st.FinishAgendaWork(w)
		}
	}
}

func (s *Server) deliverAgendaBlock(ctx context.Context, w store.AgendaWork) error {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	// Не держим календарную блокировку при межсерверном вызове. Два
	// пространства могут одновременно принять резервы друг от друга.
	if strings.HasPrefix(w.Target, "remote:") {
		if current, err := s.eng.Store().AgendaWorkCurrent(w); err != nil || !current {
			return err
		}
		if !s.agendaRouteAllowed(w.Source, w.Target) {
			return fmt.Errorf("направление резервирования выключено")
		}
		if !w.Remove && !w.End.After(time.Now()) {
			return nil
		}
		if err := s.confirmAgendaSource(w); err != nil {
			return err
		}
		if err := s.authorizeAgendaWrite(ctx, w); err != nil {
			return err
		}
		return s.sendRemoteBlock(ctx, w)
	}
	s.calendarMu.Lock()
	defer s.calendarMu.Unlock()
	if current, err := s.eng.Store().AgendaWorkCurrent(w); err != nil || !current {
		return err
	}
	if !s.agendaRouteAllowed(w.Source, w.Target) {
		return fmt.Errorf("направление резервирования выключено")
	}
	if !w.Remove && !w.End.After(time.Now()) {
		return nil
	}
	if err := s.confirmAgendaSource(w); err != nil {
		return err
	}
	if !w.Remove && w.InviteUID != "" {
		alreadyPresent, err := s.agendaTargetHasOriginal(ctx, w)
		if err != nil || alreadyPresent {
			return err
		}
	}
	err := s.applyAgendaBlockLocked(ctx, w)
	if errors.Is(err, calendar.ErrReservationRemoved) {
		return s.eng.Store().RekeyAgendaWork(w)
	}
	return err
}

// Для событий с сохранённой версией проверяем, что после постановки
// поручения источник ещё показывает тот же интервал. Потеря снимка
// останавливает доставку и сама по себе не снимает существующий резерв.
func (s *Server) confirmAgendaSource(w store.AgendaWork) error {
	if w.Remove || strings.HasPrefix(w.Source, "ews:") {
		return nil
	}
	event, err := s.eng.Store().CalendarEvent(w.SourceID)
	if err != nil {
		return err
	}
	start, end, confirmed := event.ReservationTimes()
	if !confirmed || event.Calendar != w.Source || !start.Equal(w.Start) || !end.Equal(w.End) {
		return fmt.Errorf("источник больше не подтверждает интервал")
	}
	return nil
}

func (s *Server) agendaTargetHasOriginal(ctx context.Context, w store.AgendaWork) (bool, error) {
	st := s.eng.Store()
	placement, err := st.AgendaPlacement(w.Target, w.Key)
	if err != nil || placement.Exists {
		return false, err
	}
	from, to := w.Start.AddDate(0, 0, -1), w.End.AddDate(0, 0, 1)
	var events []calendar.Event
	if account, ok := strings.CutPrefix(w.Target, "ews:"); ok {
		if s.eng.MailboxReadOnly(account) || to.After(from.AddDate(1, 0, 0)) {
			return false, nil
		}
		events, err = s.eng.ExchangeEvents(ctx, account, from.In(time.Local), to.In(time.Local))
	} else {
		events, err = st.CalendarEvents(from, to)
	}
	if err != nil {
		return false, err
	}
	for _, event := range events {
		if event.Calendar != w.Target || event.ReservationKey != "" {
			continue
		}
		uid, occurrence := event.ReservationInvitation()
		start, end, confirmed := event.ReservationTimes()
		if confirmed && uid == w.InviteUID && occurrence == w.Occurrence && start.Equal(w.Start) && end.Equal(w.End) {
			return true, nil
		}
	}
	return false, nil
}

func (s *Server) agendaRouteAllowed(source, target string) bool {
	for _, route := range s.agendaRoutes() {
		if route.From == source && route.To == target && !sameAgendaCalendar(source, target) {
			return true
		}
	}
	return false
}

func (s *Server) pollAgendaSources(ctx context.Context) {
	seen := map[string]bool{}
	for _, route := range s.agendaRoutes() {
		if seen[route.From] || ctx.Err() != nil {
			continue
		}
		seen[route.From] = true
		if strings.HasPrefix(route.From, "google:") {
			s.pollAgendaGoogle(ctx, route.From)
		}
		if account, ok := strings.CutPrefix(route.From, "ews:"); ok {
			s.pollAgendaExchange(ctx, account)
		}
	}
	s.pollVisibleGoogle(ctx, seen)
}

func (s *Server) pollAgendaGoogle(ctx context.Context, source string) {
	s.calendarMu.Lock()
	defer s.calendarMu.Unlock()
	if len(s.agendaTargets(source)) == 0 {
		return
	}
	col, err := s.googleCalendarCollection(source)
	if err != nil {
		return
	}
	provider, err := s.googleCalendar(col.Account)
	if err != nil {
		return
	}
	cursor, fullAt, err := s.eng.Store().CalendarCursor(source)
	if err != nil {
		return
	}
	pull, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	_ = s.syncGoogleCalendar(pull, provider, col, cursor, fullAt)
}

func (s *Server) pollAgendaExchange(ctx context.Context, account string) {
	s.calendarMu.Lock()
	defer s.calendarMu.Unlock()
	if len(s.agendaTargets("ews:"+account)) == 0 {
		return
	}
	now := s.calendarTime()
	from, to := meetingPeriod(now, now)
	pull, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	events, err := s.eng.ExchangeEvents(pull, account, from, to)
	if err == nil {
		_ = s.recordAgendaExchange(events)
	}
}

func (s *Server) recordAgendaExchange(events []calendar.Event) error {
	if len(events) == 0 {
		return nil
	}
	targets := s.agendaTargets(events[0].Calendar)
	if len(targets) == 0 {
		return nil
	}
	var updates []store.AgendaSourceUpdate
	for _, event := range events {
		if event.RecurringID == "" && event.ReservationKey == "" {
			updates = append(updates, store.AgendaSourceUpdate{Event: event, Targets: targets, Remove: event.InviteStatus == "Cancelled"})
		}
	}
	return s.eng.Store().RecordAgendaUpdates(updates...)
}
