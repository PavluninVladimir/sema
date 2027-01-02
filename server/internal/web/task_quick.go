package web

import "strings"

// QuickTaskList excludes task cards, settings, wiki and other project views.
func (s Screen) QuickTaskList() bool {
	base, _, _ := strings.Cut(s.Addr, "@")
	switch base {
	case "tasks:personal", "tasks:personal~working", "tasks:personal~done", "tasks:personal~hub:list":
		return true
	}
	return strings.HasPrefix(base, "tasks:personal~hub:list:")
}

type taskSections struct {
	Main, Notes, Signals []Field
	Reminder             string
}

// Group by name so fields added to the API still render with the main form.
func (b Block) TaskSections() taskSections {
	var s taskSections
	var status []Field
	for _, f := range b.Fields {
		switch {
		case f.Name == "status":
			status = append(status, f)
		case f.Name == "reminder":
			f.Label = "По сроку · в 09:00"
			s.Reminder = f.Value
			s.Signals = append([]Field{f}, s.Signals...)
		case strings.HasPrefix(f.Name, "signal_"):
			if f.Name == "signal_mode" {
				f.Label = "Способ уведомления"
			}
			s.Signals = append(s.Signals, f)
		case f.Name == "details" || f.Name == "checks" || f.Name == "comment":
			s.Notes = append(s.Notes, f)
		default:
			s.Main = append(s.Main, f)
		}
	}
	s.Main = append(s.Main, status...)
	return s
}

const quickTaskTemplate = `
{{define "quick-task"}}
<details class="task-quick">
  <summary><span aria-hidden="true">＋</span> Быстро добавить задачу</summary>
  <form autocomplete="off">
    <div class="task-quick-line">
      <input id="quick-task-text" type="text" aria-label="Название и свойства задачи" aria-describedby="quick-task-help" placeholder="Согласовать релиз завтра в 15:00 #Сёма !1" enterkeyhint="done" required>
      <button class="action primary" type="submit" disabled>Добавить</button>
      <button class="action" type="button" data-quick-cancel>Отмена</button>
    </div>
    <small id="quick-task-help">#Проект или тег · !1 высокий приоритет · Enter добавить · Esc отменить</small>
    <output role="status" aria-live="polite" aria-atomic="true"></output>
  </form>
</details>
{{end}}
{{define "task-fields"}}
  {{with .TaskSections}}
    <div class="task-main">{{range .Main}}{{template "field" .}}{{end}}</div>
    {{if .Signals}}<details class="task-signals">
      <summary>Напоминания{{if .Reminder}} · {{.Reminder}} в 09:00{{end}}</summary>
      {{range .Signals}}
        {{if eq .Name "signal_date"}}<strong>Отдельный сигнал</strong>{{end}}
        {{template "field" .}}
      {{end}}
    </details>{{end}}
    {{range .Notes}}{{template "field" .}}{{end}}
  {{end}}
{{end}}`
