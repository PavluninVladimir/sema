// Package workspace определяет полномочия в пределах одного экземпляра.
// Источник членства и правил — сервер. Ввод пользователя не меняет решение.
package workspace

import "time"

type Role string

const (
	Owner    Role = "owner"
	Admin    Role = "admin"
	Member   Role = "member"
	Reviewer Role = "reviewer"
	External Role = "external"
)

type Action string

const (
	View    Action = "view"
	Search  Action = "search"
	Compare Action = "compare"
	Output  Action = "output"
	Save    Action = "save"
	Model   Action = "model"
	Edit    Action = "edit"
	Export  Action = "export"
	Share   Action = "share"
)

type Effect string

const (
	Deny  Effect = "deny"
	Ask   Effect = "ask"
	Allow Effect = "allow"
)

type Rule struct {
	File   int64  `json:"file"`
	Action Action `json:"action"`
	Effect Effect `json:"effect"`
}

type Membership struct {
	Workspace string     `json:"workspace"`
	Account   string     `json:"account"`
	Role      Role       `json:"role"`
	Expires   *time.Time `json:"expires,omitempty"`
}

type Decision struct {
	Effect Effect `json:"effect"`
	Reason string `json:"reason"`
}

func (m Membership) Active(at time.Time) bool {
	return m.Workspace != "" && m.Account != "" && m.Role.Valid() && !at.IsZero() && (m.Expires == nil || at.Before(*m.Expires))
}

func (r Role) Valid() bool {
	switch r {
	case Owner, Admin, Member, Reviewer, External:
		return true
	}
	return false
}

func (a Action) Valid() bool {
	switch a {
	case View, Search, Compare, Output, Save, Model, Edit, Export, Share:
		return true
	}
	return false
}

// Роль ограничивает верхнюю границу. Каждое право на объект выдаётся отдельно.
func (r Role) permits(a Action) bool {
	if !a.Valid() {
		return false
	}
	switch r {
	case Owner, Admin:
		return true
	case Member:
		return a != Share
	case Reviewer:
		return a == View || a == Search || a == Compare || a == Output
	case External:
		return a == View || a == Output
	}
	return false
}

func (r Rule) Valid() bool {
	return r.File > 0 && r.Action.Valid() && (r.Effect == Deny || r.Effect == Ask || r.Effect == Allow)
}

// Decide проверяет правила, выбранные именно для файлов.
func Decide(m Membership, at time.Time, space string, file int64, a Action, blocked []Action, rules []Rule) Decision {
	var effects []Effect
	for _, r := range rules {
		if !r.Valid() {
			return Decision{Deny, "Доступ закрыт."}
		}
		if r.File == file && r.Action == a {
			effects = append(effects, r.Effect)
		}
	}
	return decide(m, at, space, file, a, blocked, effects)
}

type FactRule struct {
	Fact   int64  `json:"fact"`
	Action Action `json:"action"`
	Effect Effect `json:"effect"`
}

func (r FactRule) Valid() bool {
	return r.Fact > 0 && (r.Action == Search || r.Action == Compare) && (r.Effect == Allow || r.Effect == Deny || r.Effect == Ask)
}

func DecideFact(m Membership, at time.Time, space string, blocked []Action, r FactRule) Decision {
	if !r.Valid() {
		return Decision{Deny, "Доступ закрыт."}
	}
	return decide(m, at, space, r.Fact, r.Action, blocked, []Effect{r.Effect})
}

// Набор эффектов сформирован владельцем для одного вида, объекта и действия.
func decide(m Membership, at time.Time, space string, id int64, a Action, blocked []Action, effects []Effect) Decision {
	denied := Decision{Deny, "Доступ закрыт."}
	if !m.Active(at) || space != m.Workspace || id <= 0 || !m.Role.permits(a) {
		return denied
	}
	for _, ban := range blocked {
		if !ban.Valid() || ban == a {
			return denied
		}
	}
	result := denied
	for _, effect := range effects {
		switch effect {
		case Ask:
			result = Decision{Ask, "Требуется подтверждение владельца."}
		case Allow:
			if result.Effect != Ask {
				result = Decision{Allow, "Разрешено владельцем."}
			}
		default:
			return denied
		}
	}
	return result
}
