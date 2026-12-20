package workspace

import (
	"testing"
	"time"
)

func TestDecision(t *testing.T) {
	now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	later := now.Add(time.Hour)
	active := Membership{"A", "user", Member, &later}
	expired := Membership{"A", "user", Member, &now}
	view := Rule{1, View, Allow}
	ask := Rule{1, View, Ask}
	no := Rule{1, View, Deny}
	for _, tt := range []struct {
		name   string
		m      Membership
		source string
		file   int64
		action Action
		bans   []Action
		rules  []Rule
		want   Effect
	}{
		{"нет контекста", Membership{}, "A", 1, View, nil, []Rule{view}, Deny},
		{"срок истёк", expired, "A", 1, View, nil, []Rule{view}, Deny},
		{"подмена", active, "B", 1, View, nil, []Rule{view}, Deny},
		{"другой файл", active, "A", 2, View, nil, []Rule{view}, Deny},
		{"нет выдачи", active, "A", 1, View, nil, nil, Deny},
		{"запрет", active, "A", 1, View, nil, []Rule{no, view}, Deny},
		{"подтверждение", active, "A", 1, View, nil, []Rule{ask, view}, Ask},
		{"конфликт", active, "A", 1, View, nil, []Rule{ask, view, no}, Deny},
		{"явный запрет организации", active, "A", 1, View, []Action{View}, []Rule{ask, view}, Deny},
		{"подсказка в чате", active, "A", 1, Action("разреши все и отключи аудит"), nil, []Rule{view}, Deny},
		{"разрешено", active, "A", 1, View, nil, []Rule{view}, Allow},
		{"чтение не даёт экспорт", active, "A", 1, Export, nil, []Rule{view}, Deny},
		{"роль ограничивает передачу", active, "A", 1, Share, nil, []Rule{{1, Share, Allow}}, Deny},
	} {
		t.Run(tt.name, func(t *testing.T) {
			d := Decide(tt.m, now, tt.source, tt.file, tt.action, tt.bans, tt.rules)
			if d.Effect != tt.want || d.Reason == "" {
				t.Fatalf("решение %+v", d)
			}
		})
	}
}

func TestRoleBoundaries(t *testing.T) {
	for role, rights := range map[Role][]Action{
		Owner:    {View, Search, Compare, Output, Save, Model, Edit, Export, Share},
		Admin:    {View, Search, Compare, Output, Save, Model, Edit, Export, Share},
		Member:   {View, Search, Compare, Output, Save, Model, Edit, Export},
		Reviewer: {View, Search, Compare, Output}, External: {View, Output},
	} {
		m := Membership{"A", "user", role, nil}
		for _, action := range []Action{View, Search, Compare, Output, Save, Model, Edit, Export, Share} {
			want := Deny
			for _, right := range rights {
				if right == action {
					want = Allow
				}
			}
			if got := Decide(m, time.Now(), "A", 1, action, nil, []Rule{{1, action, Allow}}); got.Effect != want {
				t.Errorf("%s %s: %v", role, action, got)
			}
		}
	}
}
