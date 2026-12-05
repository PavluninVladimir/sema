package api

// panelAsList — на телефоне экран со списком слева открывается самим
// списком (ux-audit-fixes 6.5). Список слева на 390 точках не помещается
// и приезжал шторкой по кнопке «список»: до скрипта было четыре касания —
// «Меню», «Скрипты», «список», скрипт, — и первым человек видел не список,
// а случайный первый скрипт. В нативных приложениях наоборот: сначала
// список, касание — содержимое, «назад» — снова список.
func panelAsList(doc *Document) {
	if len(doc.Panel) == 0 {
		return
	}
	var rows []Component
	for _, п := range doc.Panel {
		if п.ID == "" || п.Kind == "heading" {
			continue
		}
		row := Component{Type: "row", Layout: "wide", Subtitle: п.Title, Caption: п.Subtitle,
			Meta: п.Meta, MetaInline: п.Meta != "",
			Actions: []Action{{Action: "$goto", Target: п.ID, Label: "Открыть"}}}
		if п.Level != "" {
			withLevel(&row, п.Level)
		}
		rows = append(rows, row)
	}
	doc.Components = []Component{{Type: "section", Children: rows}}
	doc.ToolbarActions, doc.ToolbarMenu = nil, nil
	if doc.PanelAction != nil {
		главное := *doc.PanelAction
		главное.Style = "primary"
		doc.ToolbarActions = []Action{главное}
	}
	if doc.PanelTitle != "" {
		doc.Heading = doc.PanelTitle
	}
	doc.Panel, doc.PanelAction, doc.ActivePanel = nil, nil, ""
}

// backToList — у открытого с телефона пункта такого списка обратный путь
// ведёт в список, а не шторкой слева.
func backToList(doc *Document, list, name string) {
	doc.Panel, doc.PanelAction, doc.ActivePanel = nil, nil, ""
	doc.Components = append([]Component{{Type: "crumb",
		Actions: []Action{{Action: "$goto", Target: list, Label: "‹ " + name}}}}, doc.Components...)
}
