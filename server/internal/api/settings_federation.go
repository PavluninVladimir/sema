package api

import (
	"fmt"
	"github.com/PavluninVladimir/sema/server/internal/store"
	"sort"
	"strconv"
	"strings"
	"time"
)

var fedTitles = []string{"", "Другие Сёмы", "Карточки узлов", "Подключение", "Группы", "Главный", "Разрешения", "Каталог", "Общие задачи", "История", "Безопасность", "Подтверждения", "Отключение", "Диагностика"}

func fedAddr(tab string) string { return entityAddr(agentsScreen, "", "federation-"+tab) }
func fedText(name, title, value string) Field {
	return Field{Type: "text", Name: name, Label: title, Value: value}
}
func fedPick(name, title string, options ...string) Field {
	f := Field{Type: "picker", Name: name, Label: title, Options: options}
	if len(options) > 0 {
		f.Value = options[0]
	}
	return f
}
func fedAction(name, target, label string) Action {
	return Action{Action: "fed1_" + name, Target: target, Label: label}
}
func fedDanger(name, target, label string) Action {
	a := fedAction(name, target, label)
	a.Style = "destructive"
	a.Confirm = label + "? Действие изменит доступ к данным."
	a.ConfirmOK = label
	return a
}
func fedGo(i int) Action {
	return Action{Action: "$goto", Target: fedAddr(strconv.Itoa(i)), Label: fedTitles[i]}
}
func fedTime(v int64) string { return time.Unix(v, 0).Format("02.01.2006 15:04") }
func fedStatus(status string) string {
	text := map[string]string{"queued": "В очереди", "waiting": "Ждём ответ", "running": "Выполняется", "completed": "Готово", "awaiting_confirmation": "Ждёт решения", "denied": "Отказ", "rejected": "Отклонено", "cancelled": "Отменено", "expired": "Срок истёк", "failed": "Ошибка", "revoked": "Доступ отозван", "reconciliation_required": "Нужна сверка", "effect_confirmed": "Выполнение подтверждено", "allow": "Разрешено", "deny": "Запрещено", "ask": "Спрашивать", "in": "Входящие", "out": "Исходящие", "member": "Участник", "reader": "Чтение", "paused": "Приостановлен"}[status]
	if text == "" {
		return status
	}
	return text
}

func (s *Server) buildFederation(doc *Document, tab string) error {
	page, ticket, _ := strings.Cut(tab, "-")
	i, err := strconv.Atoi(page)
	if err != nil || i < 1 || i >= len(fedTitles) {
		return store.ErrFVersion
	}
	doc.Layout = "wide"
	doc.Heading = fedTitles[i]
	doc.ToolbarActions = []Action{{Action: "$goto", Target: agentsScreen, Label: "Агенты"}}
	if i != 1 {
		doc.ToolbarActions = []Action{fedGo(1)}
	}
	add := func(c Component) { doc.Components = append(doc.Components, c) }
	row := func(title, note string, a ...Action) {
		// Меню строки доступно не во всех клиентах. Кнопки сохраняют стиль и подтверждение.
		if len(a) > 1 || len(a) == 1 && a[0].Style == "destructive" {
			add(Component{Type: "row", Title: title, Caption: note})
			add(Component{Type: "button", Actions: a})
			return
		}
		add(Component{Type: "row", Title: title, Caption: note, Actions: a})
	}
	form := func(name, title, button string, fields ...Field) {
		a := fedAction(name, "", button)
		add(Component{Type: "form", ID: "fed-" + name, Title: title, Fields: fields, Submit: &a})
	}
	if doc.offline {
		doc.partial = true
		return nil
	}
	f := s.eng.Federation()
	if !f.Enabled() {
		row("Обмен выключен", "Локальная работа доступна.", Action{Action: "$goto", Target: exchangeScreen, Label: "Обмен через агента"})
		return nil
	}
	me, e := f.Identity()
	if e != nil {
		row("Пока нет удостоверения", "Задайте ключ хранилища и подключите агента, затем разрешите ему обмен.")
		return nil
	}
	v := f.View()
	var peers, groups, ops, agents, ids []string
	list, _ := s.eng.Store().Agents()
	for _, a := range list {
		if s.eng.AgentAllowed(a.Name, "обмен") {
			agents = append(agents, a.Name)
		}
	}
	for _, p := range v.Peers {
		if p.Active() {
			peers = append(peers, p.ID)
		}
	}
	for _, g := range v.Groups {
		groups = append(groups, g.ID)
	}
	for _, r := range v.Rules {
		if r.Direction == "out" && r.Mode != "deny" {
			ids = append(ids, r.ID)
		}
	}
	group := fedPick("group", "Группа", groups...)
	if doc.deskLive {
		for _, g := range v.Groups {
			group.OptionLabels = append(group.OptionLabels, g.Title)
		}
	}
	peer := fedPick("peer", "Сёма", peers...)
	agent := fedPick("agent", "Агент", agents...)
	switch i {
	case 1:
		row("Этот Сёма", me.ID+" · "+me.Fingerprint(), Action{Action: "$copy", Target: me.Fingerprint(), Label: "Скопировать отпечаток"})
		row(fmt.Sprintf("Связей · %d", len(peers)), fmt.Sprintf("Активных поручений · %d", v.Pending))
		for _, tab := range []int{3, 2, 4, 5, 6, 7, 8, 11, 9, 10, 12, 13} {
			row(fedTitles[tab], "", fedGo(tab))
		}
	case 2:
		if doc.deskLive {
			doc.Heading = "Подключённые устройства"
			doc.ToolbarActions = []Action{{Action: "$goto", Target: spaceSettingsPrefix + "devices", Label: "К устройствам"}}
			doc.Subheading = "Сверьте отпечаток второй Сёмы с тем, что показано на её экране. Подтвердите связь с обеих сторон."
			row("Отпечаток этого Mac", me.Fingerprint(), Action{Action: "$copy", Target: me.Fingerprint(), Label: "Скопировать"})
			count := 0
			for _, p := range v.Peers {
				if p.Revoked {
					continue
				}
				count++
				name := fmt.Sprintf("Устройство %d", count)
				if p.Active() {
					row(name+" · подключено", p.Fingerprint(), Action{Action: "$goto", Target: spaceSettingsPrefix + "modes", Label: "Выбрать режим"})
				} else if p.Local {
					row(name+" · ожидает подтверждения на втором устройстве", p.Fingerprint(), fedGo(2))
				} else {
					a := fedAction("confirm", p.ID+"/"+p.Fingerprint(), "Отпечаток совпадает")
					a.Confirm = "Проверили отпечаток на втором устройстве и разрешаете подключение?"
					a.ConfirmOK = "Подтвердить связь"
					row(name+" · сверьте отпечаток", p.Fingerprint(), a)
				}
			}
			if count == 0 {
				row("Пока нет подключённых устройств", "Выберите устройство через агент или используйте код.", Action{Action: "$goto", Target: spaceSettingsPrefix + "devices", Label: "Подключить"})
			}
			row("Управление доступом", "Группы и отключение устройств.", fedGo(4), fedGo(12))
			break
		}
		for _, p := range v.Peers {
			state := "ожидает сверки"
			if p.Revoked {
				state = "отозван"
			} else if p.Active() {
				state = "подтверждён"
			}
			acts := []Action{fedGo(6), fedGo(7)}
			if !p.Revoked && !p.Active() {
				a := fedAction("confirm", p.ID+"/"+p.Fingerprint(), "Подтвердить")
				a.Confirm = "Отпечаток совпадает на обоих устройствах?"
				a.ConfirmOK = "Совпадает"
				acts = append(acts, a)
			}
			row(p.ID+" · "+state, fmt.Sprintf("v1 · %s · %s · последнее обращение %s", p.Agent, p.Fingerprint(), p.Seen), acts...)
			for _, m := range v.Members {
				if m.Peer == p.ID {
					row(fedStatus(m.Role), m.Group)
				}
			}
		}
		if len(v.Peers) == 0 {
			row("Нет связанных узлов", "Сначала создайте группу и обменяйтесь кодом.", fedGo(4), fedGo(3))
		}
	case 3:
		if doc.deskLive {
			doc.Heading = "Подключение по коду"
			doc.ToolbarActions = []Action{{Action: "$goto", Target: spaceSettingsPrefix + "devices", Label: "К устройствам"}}
			doc.Subheading = "Создайте приглашение здесь или введите код, который уже получили на втором устройстве."
		}
		if ticket != "" {
			s.mu.Lock()
			fresh := s.fedInvite
			if fresh != nil && fresh.Ticket == ticket {
				s.fedInvite = nil
			} else {
				fresh = nil
			}
			s.mu.Unlock()
			if fresh != nil && time.Now().Before(fresh.Until) {
				row("Код показывается один раз", "Передайте по независимому каналу до "+fedTime(fresh.Until.Unix()), Action{Action: "$copy", Target: fresh.Code, Label: "Скопировать код"})
			}
		}
		if len(agents) == 0 {
			row("Нужен подключённый агент", "В его карточке разрешите способность «обмен» на обеих сторонах.")
		}
		if len(groups) == 0 {
			row("Создайте группу для приглашения", "", fedGo(4))
		}
		for _, c := range v.Codes {
			label := c.Group
			if doc.deskLive {
				for _, g := range v.Groups {
					if g.ID == c.Group {
						label = g.Title
					}
				}
			}
			row(c.Agent+" · "+label, "До "+fedTime(c.Expires), fedDanger("withdraw", c.ID, "Отозвать код"))
		}
		if !doc.deskLive || len(agents) > 0 && len(groups) > 0 {
			form("invite", "Пригласить другое устройство", "Создать код", agent, group)
		}
		if !doc.deskLive || len(agents) > 0 {
			form("join", "У меня есть код", "Проверить код", agent, Field{Type: "secure", Name: "code", Label: "Одноразовый код"})
		}
		row("Сверка обоих отпечатков", "Откройте карточки узлов. Доступ появится после отдельной выдачи прав.", fedGo(2))
	case 4:
		form("newgroup", "Новая группа", "Создать", fedText("title", "Название", ""))
		for _, g := range v.Groups {
			if doc.deskLive {
				row(g.Title, "", fedGo(3))
			} else {
				row(g.Title, g.ID, Action{Action: "$copy", Target: g.ID, Label: "Скопировать"})
			}
		}
		if !doc.deskLive || len(groups) > 0 && len(peers) > 0 {
			form("member", "Участие без выдачи новых прав", "Сохранить", group, peer, fedPick("role", "Роль", "Участник", "Чтение", "Приостановлен"))
		}
		for _, m := range v.Members {
			row(m.Peer, m.Group+" · "+fedStatus(m.Role))
		}
	case 5:
		for _, g := range v.Groups {
			leader := g.Leader
			if leader == "" {
				leader = "Без главного"
			}
			row(g.Title, leader)
		}
		form("leader", "Координатор не получает дополнительных прав", "Сохранить", group, fedPick("peer", "Пусто — без главного", append([]string{"", me.ID}, peers...)...))
		form("profile", "Предпочтения выбора исполнителя", "Сохранить", group, peer, fedText("specialty", "Код операции", ""), fedText("preference", "Предпочтение от 0 до 100", "0"))
	case 6:
		for _, c := range f.Catalog() {
			ops = append(ops, c.Name)
		}
		form("rule", "Правило для одного ресурса", "Сохранить правило", group, peer, fedPick("direction", "Направление", "Входящие", "Исходящие"), fedPick("operation", "Операция", ops...), fedText("resource", "Номер чата задач или область памяти", ""), fedText("user", "Пользователь", "owner"), fedText("purpose", "Цель", "review"), fedPick("mode", "Решение", "Запретить", "Спрашивать", "Разрешить"), fedText("model", "Локальная модель для подсчёта", ""), fedText("ttl", "Срок в секундах", "3600"), fedText("calls", "Вызовы", "1"), fedText("budget", "Бюджет в копейках", "0"), fedText("bytes", "Предел байт", "16384"))
		row("Резервирование времени · calendar.reserve", "Для календаря Сёмы укажите ресурс local, пользователя owner и цель agenda. Разрешите направление отдельно на обеих сторонах. Время встречи станет видно получателю.")
		row("Смена правила отменяет прежний допуск", "Проверьте ожидающие поручения перед сохранением.", fedGo(8), fedGo(10))
	case 7:
		for _, c := range f.Catalog() {
			row(c.Name+" · "+c.Version, fmt.Sprintf("%s · %s · %s · %d коп. · %s", c.Schema, strings.Join(c.Fields, ", "), c.Effect, c.Cost, c.Method))
		}
	case 8:
		form("send", "Одно поручение или запись подписки", "Передать", fedPick("rule", "Исходящее правило", ids...), fedText("record", "Номер записи", ""), fedText("query", "Запрос или значение", ""), fedText("version", "Версия", "1"), fedText("base", "Предыдущая версия", "0"), fedText("confidence", "Уверенность от 0 до 100", "100"), Field{Type: "toggle", Name: "tombstone", Label: "Передать отметку удаления"})
		form("plan", "План для нескольких узлов", "Распределить", fedText("rule", "Идентификаторы исходящих правил через запятую", ""), fedText("query", "Общий запрос", ""), fedText("budget", "Общий бюджет в копейках", "0"), Field{Type: "toggle", Name: "auto", Label: "Выбрать исполнителя по рейтингу"})
		for _, j := range v.Jobs {
			var actions []Action
			if j.Status == "queued" || j.Status == "waiting" || j.Status == "running" {
				actions = append(actions, fedDanger("cancel", j.ID, "Отменить"))
			}
			if j.Status == "reconciliation_required" {
				actions = append(actions, fedAction("reconcile", j.ID, "Сверить"))
			}
			row(j.Operation+" · "+fedStatus(j.Status), j.Correlation+" · "+j.Peer+" · "+fedTime(j.Deadline), actions...)
			if j.Status == "completed" && j.Direction == "out" {
				if r, e := f.Result(j.ID); e == nil {
					for _, item := range r.Items {
						value := item.Title + item.Text
						if item.Count != nil {
							value = strconv.Itoa(*item.Count)
						}
						row("Результат", value)
					}
				}
			}
		}
		for _, r := range v.Copies {
			row(r.Kind+" · "+r.Record, fmt.Sprintf("%s · версия %d · доверие %d%% · %s", r.Current.Owner, r.Current.Version, r.Current.Confidence, r.Current.Value))
			if r.Conflict != nil {
				row("Другая версия", r.Conflict.Value, fedDanger("resolve", r.ID()+"/accept", "Принять"), fedAction("resolve", r.ID()+"/keep", "Оставить свою"))
			}
		}
	case 9:
		for _, a := range v.History {
			row(a.Operation+" · "+fedStatus(a.Status), fmt.Sprintf("%s · %s · %s · %d коп. · %d байт · %d мс", fedTime(a.At), a.Group, a.Correlation, a.Cost, a.Bytes, a.Delay))
		}
	case 10:
		for _, r := range v.Rules {
			acts := []Action{fedDanger("drop", r.ID, "Отозвать"), {Action: "$copy", Target: r.ID, Label: "Скопировать ID"}}
			if r.Direction == "in" && (strings.HasPrefix(r.Operation, "sync.") || r.Operation == "event.notice") {
				acts = append(acts, fedAction("subscribe", r.ID, "Подписаться"), fedDanger("unsubscribe", r.ID, "Удалить подписку и кэш"))
			}
			row(fedStatus(r.Direction)+" · "+r.Operation+" · "+fedStatus(r.Mode), fmt.Sprintf("%s · %s · %s · %s · %d вызовов до %s", r.Peer, r.Group, r.Resource, r.User, r.Remaining, fedTime(r.Until)), acts...)
		}
		row("Отказы", strconv.Itoa(v.Failures), fedGo(9))
	case 11:
		for _, j := range v.Jobs {
			if j.Status == "awaiting_confirmation" {
				q, err := f.ApprovalDetails(j.ID, j.Digest)
				if err != nil {
					continue
				}
				key := j.ID + "/" + j.Digest
				row("Ресурс "+q.Resource+" · "+q.User, q.Purpose+" · "+strings.Join(q.Fields, ", ")+" · "+q.Record)
				if v := q.Interval; v != nil {
					if v.Remove {
						row("Снять резерв времени", v.Key)
					} else {
						row("Занять время без приглашений", time.Unix(v.Start, 0).UTC().Format("02.01.2006 15:04")+" — "+time.Unix(v.End, 0).UTC().Format("02.01.2006 15:04")+" UTC · "+v.Key)
					}
				}
				if q.Query != "" {
					row("Текст запроса", q.Query)
				}
				if q.Change != nil {
					row("Изменение "+q.Change.Record, q.Change.Value)
				}
				row(j.Operation+" · "+fedStatus(j.Direction), fmt.Sprintf("%s · %s · %d коп. · до %s", j.Peer, j.Group, j.Cost, fedTime(j.Deadline)), fedAction("approve", key, "Разрешить один раз"), fedAction("reject", key, "Отклонить"))
			}
		}
	case 12:
		row("Последствия отключения", fmt.Sprintf("Ожидает работ · %d. Записей в управляемом кэше · %d. Удалённые копии останутся у получателей.", v.Pending, len(v.Copies)))
		for _, p := range v.Peers {
			if !p.Revoked {
				row(p.ID, p.Fingerprint(), fedDanger("revoke", p.ID, "Отключить узел"))
			}
		}
		row("Смена ключа", "Все связи потребуют повторного подтверждения.", fedDanger("rotate", "", "Сменить ключ"))
	case 13:
		row("Очередь и расходы", fmt.Sprintf("Ожидают %d · отказы %d · %d коп.", v.Pending, v.Failures, v.Cost))
		for _, p := range v.Peers {
			if p.Active() {
				state := "агент недоступен"
				if f.Online(p.Agent) {
					state = "агент подключён"
				}
				row(p.ID, "v1 · "+state+" · "+p.Fingerprint(), fedAction("ping", p.ID, "Проверить связь"))
			}
		}
		var keys []string
		for k := range v.Limits {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			a := fedAction("limit", k, "Изменить")
			a.Prompt = "Новое значение"
			a.Value = strconv.Itoa(v.Limits[k])
			row(k, a.Value, a)
		}
	}
	if len(doc.Components) == 0 {
		row("Пока нет записей", "")
	}
	return nil
}
