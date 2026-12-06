package api

import "testing"

// Узел «Почта» показывает, сколько ждёт, а не сумму итога и его частей:
// 160 ждущих в двух ящиках — это 160, а не 480 (ux-audit-fixes 6.3).
func TestNodeCountDoesNotCountTwice(t *testing.T) {
	ящики := []Screen{
		{ID: "inbox", Badge: "160"},
		{ID: "inbox@a@example.com", Badge: "6"},
		{ID: "inbox@b@example.com", Badge: "154", Level: LevelWarn},
	}
	cases := []struct {
		name  string
		node  Screen
		count string
	}{
		{"своё число узла — итог", Screen{ID: "mail", Badge: "160", Children: ящики}, "160"},
		{"своего нет — сводный ребёнок", Screen{ID: "mail", Children: ящики}, "160"},
		{"сводного нет — сумма", Screen{ID: "chats", Children: []Screen{{ID: "chat:1", Badge: "2"}, {ID: "chat:2", Badge: "3"}}}, "5"},
		{"внуки тоже считаются", Screen{ID: "g", Children: []Screen{{ID: "x", Children: []Screen{{ID: "chat:3", Badge: "4"}}}, {ID: "chat:4", Badge: "1"}}}, "5"},
		{"пусто — пусто", Screen{ID: "files"}, ""},
	}
	for _, c := range cases {
		got, _ := childSummary(c.node, c.node.Badge, "")
		if got != c.count {
			t.Errorf("%s: %q, ждали %q", c.name, got, c.count)
		}
	}
	if _, level := childSummary(Screen{ID: "mail", Badge: "160", Children: ящики}, "160", ""); level != LevelWarn {
		t.Errorf("худший уровень детей потерян: %q", level)
	}
}
