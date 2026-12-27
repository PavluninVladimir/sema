package api

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

// Строка уведомления по аудиту 5 декабря 2026 (ux-audit-fixes 7.3–7.8):
// что случилось, почему это вам, что будет — и одно действие плюс «Позже».
// Остальное — в «···»; на телефоне касание открывает шторку с полным текстом.

// notifyClosedBy — подпись решения, принятого кнопкой на экране. По ней
// экран находит только что закрытое и показывает «Закрыто · Вернуть»:
// закрытое командой («Выполнить») вернуть нельзя, и строки отмены у него нет.
const notifyClosedBy = "вы"

// notifyUndoFor — сколько живёт строка «Закрыто · Вернуть».
const notifyUndoFor = 5 * time.Second

// Виды записи по-человечески — заголовки групп экрана.
var notifyKindTitle = map[string]string{
	store.NotifyKindDecide: "Решить",
	store.NotifyKindDo:     "Сделать",
	store.NotifyKindKnow:   "Знать",
}

// ruWeekdayIn — «в среду», «во вторник»: день недели с предлогом.
var ruWeekdayIn = [...]string{"в воскресенье", "в понедельник", "во вторник", "в среду", "в четверг", "в пятницу", "в субботу"}

// ruWeekdayTo — «до среды»: день недели после «до».
var ruWeekdayTo = [...]string{"до воскресенья", "до понедельника", "до вторника", "до среды", "до четверга", "до пятницы", "до субботы"}

func dayOf(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
}

// daysBetween — сколько календарных дней от a до b (b позже — больше нуля).
func daysBetween(a, b time.Time) int {
	return int(dayOf(b).Sub(dayOf(a)).Round(24*time.Hour) / (24 * time.Hour))
}

// humanWhen — когда это было (или будет) словами (7.8): в пределах недели —
// «сегодня в 9:59», «вчера в 9:59», «в среду в 10:00», «завтра в 9:00»;
// дальше — «3 декабря», а другого года — «3 декабря 2025».
func humanWhen(t, now time.Time) string {
	t = t.In(now.Location())
	at := fmt.Sprintf("в %d:%02d", t.Hour(), t.Minute())
	switch d := daysBetween(now, t); {
	case d == 0:
		return "сегодня " + at
	case d == -1:
		return "вчера " + at
	case d == 1:
		return "завтра " + at
	case d > -7 && d < 7:
		return ruWeekdayIn[t.Weekday()] + " " + at
	}
	s := fmt.Sprintf("%d %s", t.Day(), monthNames[t.Month()-1])
	if t.Year() != now.Year() {
		s += fmt.Sprintf(" %d", t.Year())
	}
	return s
}

// humanWhenText — то же для строки RFC3339 из базы.
func humanWhenText(rfc string) string {
	t, err := time.Parse(time.RFC3339, rfc)
	if err != nil {
		return ""
	}
	return humanWhen(t, time.Now())
}

// duePill — срок капсулой (7.8): «просрочено на 1 день» тревогой,
// «сегодня до 18:00» вниманием, дальше — спокойно: «завтра до 9:00»,
// «до среды», «до 3 декабря».
func duePill(due, now time.Time) Badge {
	due = due.In(now.Location())
	at := fmt.Sprintf("%d:%02d", due.Hour(), due.Minute())
	if !due.After(now) {
		late := now.Sub(due)
		if days := daysBetween(due, now); days >= 1 {
			return Badge{Text: "просрочено на " + plural(days, "день", "дня", "дней"), Level: LevelAlert}
		}
		hours := int(late.Hours())
		if hours < 1 {
			return Badge{Text: "срок наступил", Level: LevelAlert}
		}
		return Badge{Text: "просрочено на " + plural(hours, "час", "часа", "часов"), Level: LevelAlert}
	}
	switch d := daysBetween(now, due); {
	case d == 0:
		return Badge{Text: "сегодня до " + at, Level: LevelWarn}
	case d == 1:
		return Badge{Text: "завтра до " + at, Level: LevelInfo}
	case d < 7:
		return Badge{Text: ruWeekdayTo[due.Weekday()], Level: LevelInfo}
	}
	text := fmt.Sprintf("до %d %s", due.Day(), monthNames[due.Month()-1])
	if due.Year() != now.Year() {
		text += fmt.Sprintf(" %d", due.Year())
	}
	return Badge{Text: text, Level: LevelInfo}
}

// notifyGroupOf — группа экрана: решения, наступившие дела, «Скоро» (дело
// со сроком впереди или отложенное) и «Знать». Счётчик меню — первые две.
func notifyGroupOf(n *store.Notification, now time.Time) string {
	if _, snoozed := snoozedUntil(n); snoozed {
		return "soon"
	}
	kind := n.Kind
	if kind == "" {
		kind = store.NotifyKindOf(n)
	}
	if kind == store.NotifyKindDo && n.Due != "" {
		if t, err := time.Parse(time.RFC3339, n.Due); err == nil && t.After(now) {
			return "soon"
		}
	}
	return kind
}

// notifyRowWhy — строка записи. почему — отчего запись молчит (канал не
// доставил); проверка приходит готовой на весь список.
func (s *Server) notifyRowWhy(n *store.Notification, expanded bool, почему func(*store.Notification) string) Component {
	now := time.Now()
	g := engine.NotifySourceGroup(n)
	var badges []Badge
	// капсула — срок или «срочно»: точка цвета без слова непонятна (7.14).
	// Источник капсулой больше не называется — он стоит в подписи
	if n.State == store.NotifyOpen {
		if t, err := time.Parse(time.RFC3339, n.Due); err == nil && n.Due != "" {
			badges = append(badges, duePill(t, now))
		} else if n.Level == LevelAlert {
			badges = append(badges, Badge{Text: "срочно", Level: LevelAlert})
		}
	} else {
		state := map[string]string{store.NotifyDone: "сделано", store.NotifyDismissed: "скрыто", store.NotifyReplaced: "заменено"}[n.State]
		if n.DecidedBy != "" {
			state += " · " + n.DecidedBy
		}
		badges = []Badge{{Text: state, Color: "#8E8E93"}}
	}
	// подпись: почему вам · что будет · откуда и когда. Почему — правило
	// или причина, видна без раскрытия (7.3)
	var parts []string
	why := engine.NotifyWhy(n)
	if why != "" && !strings.Contains(n.Title, why) {
		parts = append(parts, why)
	}
	if n.Summary != "" && n.Summary != why && !strings.Contains(n.Title, n.Summary) {
		parts = append(parts, n.Summary)
	}
	parts = append(parts, sourceTitle[g]+" · "+humanWhenText(n.Updated))
	if отложено, ok := snoozedUntil(n); ok {
		parts = append([]string{"отложено до " + humanWhen(отложено, now)}, parts...)
	}
	// молчание — впереди всего: запись ушла никуда, и это важнее остального
	if почему != nil {
		if нет := почему(n); нет != "" {
			parts = append([]string{нет}, parts...)
			badges = append(badges, Badge{Text: "молчит", Level: LevelWarn})
		}
	}
	if len(badges) > 2 {
		badges = badges[:2]
	}
	var props []Prop
	for _, f := range n.Fields {
		// правило уже названо в подписи, а число писем — в заголовке
		if f.Value == "" || f.Label == "Правило" || f.Label == "Писем" {
			continue
		}
		props = append(props, Prop{Label: f.Label, Value: f.Value, Color: notifyColor[f.Level]})
	}
	id := strconv.FormatInt(n.ID, 10)
	var cmds []CmdRow
	var actions, menu []Action
	if n.State == store.NotifyOpen {
		kind := n.Kind
		if kind == "" {
			kind = store.NotifyKindOf(n)
		}
		var primary *Action
		var decisions []Action
		for i, a := range n.Actions {
			target := fmt.Sprintf("%d~%d", n.ID, i)
			switch a.Kind {
			case "ssh":
				cmds = append(cmds, CmdRow{Text: a.Cmd, Note: a.Label, Actions: []Action{
					{Action: "notify_act", Target: target, Label: "Выполнить", Style: "primary",
						Confirm: "Выполнить на " + a.Host + ":\n" + a.Cmd, ConfirmOK: "Выполнить"},
					{Action: "notify_state", Target: id + "~dismiss", Label: "Отклонить", Style: "link"}}})
			case "goto":
				// переход — касанием строки; кнопкой он не рисуется (tidyRow)
				screen := a.Screen
				if screen == "" {
					screen = a.Ref
				}
				if screen != "" {
					actions = append(actions, Action{Action: "$goto", Target: screen, Label: a.Label})
				}
			case "done", "dismiss":
				// «Готово» и «Скрыть» — одни слова на все записи (7.4), что бы
				// ни написал источник: «Понял», «Сделано», «Не нужно»
			default:
				act := Action{Action: "notify_act", Target: target, Label: a.Label}
				if primary == nil {
					act.Style = "primary"
					primary = &act
				} else {
					decisions = append(decisions, act)
				}
			}
		}
		done := Action{Action: "notify_state", Target: id + "~done", Label: "Готово", Swipe: "left"}
		if primary == nil && kind != store.NotifyKindDecide && len(cmds) == 0 {
			done.Style = "primary"
			primary = &done
		}
		if primary != nil {
			actions = append(actions, *primary)
		}
		// «Позже» — одно слово с вариантами сроков (7.4); смахивание вправо
		// берёт первый
		later := Action{Action: "$later", Label: "Позже"}
		for i, когда := range s.eng.SnoozeOptions() {
			o := Action{Action: "notify_snooze", Target: id + "~" + когда, Label: когда}
			if i == 0 {
				o.Swipe = "right"
			}
			later.Options = append(later.Options, o)
		}
		actions = append(actions, later)
		menu = append(menu, decisions...)
		if what, _ := s.eng.NotifyMuteTarget(n); what != "" {
			menu = append(menu, Action{Action: "notify_mute", Target: id, Label: "Не показывать такие"})
		}
		if chat := s.eng.NotifyChatID(n.ID); chat > 0 {
			menu = append(menu, Action{Action: "$goto", Target: "chat:" + strconv.FormatInt(chat, 10), Label: "Открыть чат"})
		} else {
			menu = append(menu, Action{Action: "notify_chat", Target: id, Label: "Спросить Сёму"})
		}
		if kind != store.NotifyKindDecide && len(cmds) == 0 {
			menu = append(menu, Action{Action: "notify_state", Target: id + "~dismiss", Label: "Скрыть"})
		}
	} else {
		actions = []Action{{Action: "notify_undo", Target: id, Label: "Вернуть", Style: "link"}}
	}
	// точка — только рядом со словом (7.14): цвет без слова не прочитать, а
	// диктор его не произносит вовсе. Уровень точки — у первой капсулы
	dot := ""
	if n.State == store.NotifyOpen && len(badges) > 0 {
		dot = badges[0].Level
	}
	row := Component{Type: "row", Layout: "wide", ID: fmt.Sprintf("notify-%d", n.ID), Style: "notify",
		Level: dot, Dot: levelDot(dot),
		Subtitle: n.Title, Caption: strings.Join(parts, " · "), Badges: badges, Actions: actions, Menu: menu,
		Props: props, Cmds: cmds}
	картинка, естьКартинка := recordFile(n)
	if len(props) > 0 || len(cmds) > 0 {
		row.Expandable = true
		row.Expanded = expanded
	}
	if естьКартинка {
		// картинкой, а не рамкой: файл отдаётся с запретом встраивания
		row.Image = fmt.Sprintf("/api/files/%d", картинка)
		row.Expandable = true
		row.Expanded = true
	}
	return row
}

// notifyUndoRows — «Закрыто · Вернуть» на месте только что закрытого
// кнопкой экрана (7.5). Клиент убирает строку через пять секунд; после
// этого запись живёт в «Истории» со своей «Вернуть».
func (s *Server) notifyUndoRows(desk bool) []Component {
	since := time.Now().Add(-notifyUndoFor).Format(time.RFC3339)
	var rows []Component
	for _, n := range s.eng.Store().RecentlyClosedBy(notifyClosedBy, since) {
		if desk && !deskAlertSource(n) {
			continue
		}
		rows = append(rows, Component{Type: "row", Layout: "wide", ID: fmt.Sprintf("undo-%d", n.ID), Style: "undo",
			Subtitle: "Закрыто: " + n.Title,
			Actions:  []Action{{Action: "notify_undo", Target: strconv.FormatInt(n.ID, 10), Label: "Вернуть", Style: "primary"}}})
	}
	return rows
}

// waitingChatLine — одна строка в главном чате вместо карточек (7.10): «2
// решения и 1 дело ждут вас». Карточки решений, рождённых в разговоре,
// живут в самой переписке; здесь — только счёт и переход.
func waitingChatLine(decide, do int) string {
	var parts []string
	if decide > 0 {
		parts = append(parts, plural(decide, "решение", "решения", "решений"))
	}
	if do > 0 {
		parts = append(parts, plural(do, "дело", "дела", "дел"))
	}
	verb := "ждут вас"
	if decide+do == 1 {
		verb = "ждёт вас"
	}
	return strings.Join(parts, " и ") + " " + verb
}
