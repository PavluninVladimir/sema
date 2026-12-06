package engine

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

// Уведомления понятнее (ux-audit-fixes, группа 7): вид записи по тому, что
// нужно от человека, причина одной строкой, «Не показывать такие» с отменой
// и свои адреса, которые «без ответа» не поднимает.

var (
	// notifyCounterAllDef — счётчик меню считает всё открытое, как до
	// 5 декабря 2026. По умолчанию — только то, что ждёт человека: решения
	// и дела с наступившим сроком
	notifyCounterAllDef = store.DefFlag("notify.counter_all", false)
	// ownAliasesDef — адреса владельца кроме адресов ящиков (псевдонимы,
	// старые адреса), через запятую: письмо от них не «ждёт ответа»
	ownAliasesDef = store.DefText("mail.own_aliases", "")
)

// NotifyCounterAllKey и OwnAliasesKey — ключи для экрана настроек.
var (
	NotifyCounterAllKey = notifyCounterAllDef.Key
	OwnAliasesKey       = ownAliasesDef.Key
)

// NotifyCounter — сколько записей ждёт человека: решения и дела, срок
// которых наступил. «К сведению» и отложенное не считаются — пять отчётов
// и два решения дают «2» (ux-audit-fixes 7.2). Экран раскладывает записи
// теми же видами, поэтому число в меню совпадает с «Решить» и «Сделать».
func (e *Engine) NotifyCounter() int {
	if e.store.SettingFlag(notifyCounterAllDef) {
		return e.store.CountOpenNotifications("info")
	}
	return e.store.CountWaitingNotifications()
}

// NotifyCounterAll — считает ли счётчик всё открытое.
func (e *Engine) NotifyCounterAll() bool { return e.store.SettingFlag(notifyCounterAllDef) }

// NotifyWhy — почему запись пришла именно вам, одной строкой: правило,
// названная причина или итог записи. Строка видна без раскрытия и уходит
// второй строкой пуша, поэтому содержимого писем в ней нет — только имя
// правила или слова самого Сёмы.
func NotifyWhy(n *store.Notification) string {
	for _, f := range n.Fields {
		if strings.TrimSpace(f.Value) == "" {
			continue
		}
		switch f.Label {
		case "Правило":
			return "по правилу «" + f.Value + "»"
		case "Причина", "Почему":
			return f.Value
		}
	}
	return n.Summary
}

// NotifyMuteTarget — что заглушит «Не показывать такие» у записи: адрес
// отправителя у почтовых, ключ у остальных. Решения заглушать нельзя —
// команда или права никуда не денутся, а запись о них пропадёт; пусто —
// кнопки у записи нет.
func (e *Engine) NotifyMuteTarget(n *store.Notification) (what, title string) {
	if n.Kind == store.NotifyKindDecide || n.Key == "" {
		return "", ""
	}
	if n.Source == "mail" {
		if id := notificationMessage(n); id > 0 {
			if m, err := e.store.Message(id); err == nil && m.FromAddr != "" {
				addr := strings.ToLower(strings.TrimSpace(m.FromAddr))
				return "sender:" + addr, "Письма от " + addr
			}
		}
		if addr, ok := strings.CutPrefix(n.Key, "noreply:"); ok {
			return "sender:" + addr, "Письма от " + addr
		}
		return "", ""
	}
	return "key:" + n.Key, n.Title
}

// NotifyMuteLike — «Не показывать такие»: запись закрывается, а
// отправитель или ключ уходит в тишину. «Вернуть» снимает и то и другое.
func (e *Engine) NotifyMuteLike(id int64, by string) error {
	n, ok := e.store.Notification(id)
	if !ok {
		return fmt.Errorf("уведомления %d нет", id)
	}
	what, title := e.NotifyMuteTarget(n)
	if what == "" {
		return fmt.Errorf("такую запись заглушить нельзя: она держит решение")
	}
	if err := e.store.MuteNotify(what, title, id, by); err != nil {
		return err
	}
	return e.store.SetNotificationState(id, store.NotifyDismissed, by)
}

// NotifyUndo — «Вернуть» после «Готово», «Скрыть» или «Не показывать
// такие»: запись снова открыта, тишина, заведённая ею, снята.
func (e *Engine) NotifyUndo(id int64) error {
	if _, ok := e.store.Notification(id); !ok {
		return fmt.Errorf("уведомления %d нет", id)
	}
	e.store.UnmuteByNotification(id)
	return e.store.SetNotificationState(id, store.NotifyOpen, "")
}

// mutedKey — заглушена ли запись по ключу.
func (e *Engine) mutedKey(n *store.Notification) bool {
	return n.Key != "" && n.Source != "mail" && store.NotifyKindOf(n) != store.NotifyKindDecide &&
		e.store.NotifyMuted("key:"+n.Key)
}

// IsOwnAddress — адрес принадлежит владельцу: адрес или имя входа ящика,
// их варианты с «+метка», Gmail без точек, семья доменов Яндекса, и
// псевдонимы из настройки mail.own_aliases.
func (e *Engine) IsOwnAddress(addr string) bool {
	want := canonMailbox(addr)
	if want == "" {
		return false
	}
	var own []string
	for _, a := range e.Accounts() {
		own = append(own, a.Username, a.Name)
	}
	own = append(own, strings.Split(e.store.SettingText(ownAliasesDef), ",")...)
	for _, o := range own {
		if canonMailbox(o) == want {
			return true
		}
	}
	return false
}

// canonMailbox — адрес без регистра, «+метки», точек Gmail и с одним именем
// у доменов Яндекса: так один ящик узнаётся под любым своим написанием.
func canonMailbox(addr string) string {
	addr = strings.ToLower(strings.TrimSpace(addr))
	if i := strings.LastIndex(addr, "<"); i >= 0 {
		addr = strings.TrimSuffix(addr[i+1:], ">")
	}
	user, domain, ok := strings.Cut(addr, "@")
	if !ok || user == "" || domain == "" {
		return ""
	}
	if i := strings.Index(user, "+"); i > 0 {
		user = user[:i]
	}
	switch domain {
	case "googlemail.com", "gmail.com":
		domain = "gmail.com"
		user = strings.ReplaceAll(user, ".", "")
	case "ya.ru", "yandex.ru", "yandex.com", "yandex.by", "yandex.kz", "yandex.ua":
		domain = "yandex.ru"
		user = strings.ReplaceAll(user, "-", ".")
	}
	return user + "@" + domain
}

// noReplyKey — ключ записи «ждёт ответа»: одна запись на отправителя, сколько
// бы писем от него ни ждало (ux-audit-fixes 7.6).
const noReplyKey = "noreply:"

// noReplyNotify — письмо от человека ждёт ответа. Письма от самих ящиков и
// псевдонимов владельца не поднимаются (7.7); второе письмо того же адреса
// не заводит вторую запись, а прибавляет к счёту первой (7.6). Срок берётся
// по первому письму: дольше всех ждёт оно.
func (e *Engine) noReplyNotify(p map[string]any, msgID int64, rule *store.NotifyRule, from, subject string, open, drop store.NotifyAction) {
	addr := strings.ToLower(strings.TrimSpace(strOf(p["from"])))
	if addr == "" || e.IsOwnAddress(addr) || e.store.NotifyMuted("sender:"+addr) {
		return
	}
	key := noReplyKey + addr
	ref := fmt.Sprintf("mail:%d", msgID)
	date, _ := time.Parse(time.RFC3339, strOf(p["date"]))
	due := date.AddDate(0, 0, rule.Days)
	due = time.Date(due.Year(), due.Month(), due.Day(), 9, 0, 0, 0, time.Local)
	letters := 1
	if prev, ok := e.store.OpenNotificationByKey(key); ok {
		if prev.Ref == ref {
			return // то же письмо второй раз
		}
		letters = noReplyLetters(prev) + 1
		if t, err := time.Parse(time.RFC3339, prev.Due); err == nil && t.Before(due) {
			due = t
		}
	}
	title := from + " ждёт ответа · «" + subject + "»"
	if letters > 1 {
		title = from + ": " + plural(letters, "письмо ждёт", "письма ждут", "писем ждут") + " ответа"
	}
	_, _ = e.Notify(&store.Notification{
		Key: key, Source: "mail", Level: "ok", Ref: ref, // ждёт: поднимется задачей «Сроки», если ответа не будет
		Title: title, Summary: "проверю ответ " + humanWhen(due),
		Due: due.Format(time.RFC3339), RemindAt: due.Format(time.RFC3339),
		Fields: []store.NotifyField{{Label: "От кого", Value: from}, {Label: "Писем", Value: strconv.Itoa(letters)},
			{Label: "Ящик", Value: strOf(p["account"])}, {Label: "Правило", Value: rule.Title}},
		Actions: []store.NotifyAction{open, {Label: "Готово", Kind: "done"}, drop},
	})
}

// noReplyLetters — сколько писем уже ждёт в записи.
func noReplyLetters(n *store.Notification) int {
	for _, f := range n.Fields {
		if f.Label == "Писем" {
			if v, err := strconv.Atoi(f.Value); err == nil && v > 0 {
				return v
			}
		}
	}
	return 1
}
