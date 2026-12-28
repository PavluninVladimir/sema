package web

import (
	"slices"
	"strings"
)

type deskNavigation struct {
	Owner    string
	Roots    []deskNavItem
	Bell     *deskNavItem
	Settings *deskNavItem
	Agenda   bool
	Title    string
	Add      *Button
	Context  []Item
	Footer   []FooterLine
	Toggle   bool
	Calendar bool
}

type deskNavItem struct {
	Item
	Route  string
	Family string
}

func deskShellNavigation(scr Screen) deskNavigation {
	out := deskNavigation{Owner: scr.Owner, Footer: scr.Footer, Toggle: len(scr.Panel) != 0 || scr.PanelTitle != ""}
	out.Calendar = deskAddressIn(scr.Addr, "calendar")
	rootKeys := make(map[string]bool, len(scr.Items))
	var active *Item
	best := 0
	for i := range scr.Items {
		item := &scr.Items[i]
		if key := deskItemKey(*item); key != "" {
			rootKeys[key] = true
		}
		if score := deskActiveScore(*item, scr); score > best {
			active, best = item, score
		}
	}
	seen := map[string]bool{}
	for i := range scr.Items {
		raw := scr.Items[i]
		key := deskItemKey(raw)
		route := deskItemRoute(raw)
		if route == "" || seen[key] {
			continue
		}
		seen[key] = true
		raw.Selected = active == &scr.Items[i]
		item := deskNavItem{Item: raw, Route: route, Family: key}
		switch key {
		case "notifications":
			item.Name = "Уведомления"
			out.Bell = &item
		case "settings":
			out.Settings = &item
		case "agenda":
			out.Agenda = route == "agenda"
		default:
			out.Roots = append(out.Roots, item)
		}
	}
	if out.Settings == nil {
		if item := deskFindItem(scr.Items, "settings"); item != nil {
			settings := deskNavItem{Item: *item, Route: deskItemRoute(*item), Family: "settings"}
			out.Settings = &settings
		}
	}
	slices.SortStableFunc(out.Roots, func(a, b deskNavItem) int {
		return deskSectionRank(a) - deskSectionRank(b)
	})
	if active != nil && (scr.PanelKind == "mail" || !out.Toggle) {
		out.Title, out.Add = active.Name, active.Add
		out.Context = deskContextItems(active.Children, rootKeys)
		out.Toggle = out.Toggle || len(out.Context) != 0 || out.Add != nil
	}
	return out
}

func deskSectionRank(item deskNavItem) int {
	switch item.Family {
	case "inbox":
		return 0
	case "calendar":
		return 1
	case "tasks:personal", "tasks:personal~wiki":
		return 2
	}
	if item.Pinned {
		return 3
	}
	return 4
}

func deskItemKey(item Item) string {
	if item.Key != "" {
		return item.Key
	}
	return deskItemRoute(item)
}

func deskItemRoute(item Item) string {
	if item.Go != "" {
		return item.Go
	}
	return item.Addr
}

func deskActiveScore(item Item, scr Screen) int {
	key := deskItemKey(item)
	if key == "" {
		return 0
	}
	if key == "inbox" && (scr.PanelKind == "mail" || deskAddressIn(scr.Tab, "mail-client") || deskAddressIn(scr.Addr, "msg")) {
		return 100
	}
	if key == scr.Addr || item.Addr == scr.Addr && scr.Addr != "" {
		return 90
	}
	if item.Selected || deskFindItem(item.Children, scr.Addr) != nil {
		return 70
	}
	if scr.Addr == "" || !deskAddressIn(scr.Addr, key) {
		for _, child := range item.Children {
			if deskActiveScore(child, scr) > 0 {
				return 50
			}
		}
		return 0
	}
	return 40 + min(len(key), 25)
}

func deskFindItem(items []Item, key string) *Item {
	if key == "" {
		return nil
	}
	for i := range items {
		item := &items[i]
		if deskItemKey(*item) == key || item.Addr == key {
			return item
		}
		if child := deskFindItem(item.Children, key); child != nil {
			return child
		}
	}
	return nil
}

func deskContextItems(items []Item, rootKeys map[string]bool) []Item {
	var out []Item
	for _, item := range items {
		key := deskItemKey(item)
		children := deskContextItems(item.Children, rootKeys)
		if rootKeys[key] {
			out = append(out, children...)
			continue
		}
		item.Children = children
		item.IsNode = len(children) > 0
		if !item.IsNode && item.Addr == "" {
			item.Addr = item.Go
		}
		if item.IsNode || item.Addr != "" {
			out = append(out, item)
		}
	}
	return out
}

func deskAddressIn(addr, section string) bool {
	tail, ok := strings.CutPrefix(addr, section)
	return ok && (tail == "" || strings.ContainsRune(":@~/", rune(tail[0])))
}

func deskContentKind(scr Screen) string {
	if scr.FirstRun {
		return "setup"
	}
	if scr.PanelKind == "mail" {
		return "mail"
	}
	if scr.Active == "memory" {
		return "memory"
	}
	for _, section := range []struct{ addr, kind string }{
		{"calendar", "calendar"}, {"agenda", "agenda"},
		{"inbox", "mail"}, {"mail-client", "mail"}, {"msg", "mail"}, {"senders", "mail"},
		{"memory", "memory"}, {"tasks:personal~wiki", "wiki"}, {"tasks", "tasks"},
		{"files", "files"}, {"settings:memory", "memory"}, {"settings:models", "models"},
		{"settings:agents", "agents"}, {"settings:federation", "agents"}, {"settings", "settings"},
		{"health", "health"}, {"ask", "chat"}, {"chat", "chat"}, {"chats", "chat"},
		{"notifications", "notifications"}, {"modules", "modules"}, {"scripts", "scripts"},
		{"setup", "setup"},
	} {
		if deskAddressIn(scr.Addr, section.addr) {
			return section.kind
		}
	}
	return "general"
}

func deskRailIcon(item deskNavItem) string {
	switch item.Family {
	case "inbox":
		return "desk-mail"
	case "calendar":
		return "desk-calendar"
	case "tasks:personal":
		return "desk-list-checks"
	case "tasks:personal~wiki":
		return "desk-book-open"
	case "tasks":
		return "desk-clock"
	case "ask":
		return "desk-messages-square"
	case "files":
		return "desk-files"
	case "scripts":
		return "desk-code-xml"
	case "modules":
		return "desk-puzzle"
	case "health":
		return "desk-activity"
	case "settings":
		return "desk-settings"
	case "notifications":
		return "desk-bell"
	case "mail-client:folders":
		return "desk-folder"
	case "mail-client:drafts":
		return "desk-file"
	case "mail-client:sent":
		return "desk-send"
	}
	if strings.HasPrefix(item.Family, "inbox@") {
		return "desk-inbox"
	}
	if strings.HasPrefix(item.Family, "mail-client:folder~") {
		return "desk-folder"
	}
	return "desk-blocks"
}
