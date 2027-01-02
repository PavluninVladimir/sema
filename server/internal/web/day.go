package web

type DayEvent struct {
	Block
	Stamp, Project string
}
type DayView struct {
	Projects                   []Item
	Title, Date, Notice, Clock string
	Week                       Block
	Add                        Button
	Tasks, Closed              []Block
	ClosedTitle                string
	Hours                      []DayHour
	Conflict                   *Block
}

type DayHour struct {
	Label      string
	Work, Mail []DayEvent
}

const dayTemplate = `
{{define "day-task"}}
<div class="day-task">
  {{range .Buttons}}<button type="button" class="day-check" {{attrs .}} aria-label="{{.Name}} · {{$.Title}}" title="{{.Name}}">{{if eq .Action "personal_reopen"}}✓{{end}}</button>{{end}}
  <div><a href="#screen={{.GoTo}}">{{.Title}}</a>
    <div class="day-links"><span><i style="background-color:{{.Tone}}"></i>{{.Caption}}</span>
      {{range .Links}}<button type="button" {{attrs .}}>{{icon "desk-file" "icon-16"}}{{.Name}}</button>{{end}}
    </div>
  </div>{{if .Meta}}<time>{{.Meta}}</time>{{end}}
</div>
{{end}}
{{define "day-event"}}
<div class="day-event {{.Style}}" style="--day-color:{{.Tone}};{{if .Meta}}margin-block-start:{{.Meta}}px{{end}}" title="{{.Title}} · {{.Text}} · {{.Caption}}">
  <a href="#screen={{.GoTo}}"><strong>{{.Title}}</strong></a>
  <span><time>{{.Text}}</time>{{if .Stamp}}<button type="button" class="day-change" aria-label="Изменить проект · {{.Title}}">{{.Caption}} ⌄</button>{{else}}<small>{{.Caption}}</small>{{end}}</span>
  {{if .Stamp}}<dialog class="day-transfer" aria-label="Изменить проект встречи">
    <form hx-post="/do" hx-target="#window" hx-swap="innerHTML">
      <input type="hidden" name="action" value="desk_transfer_meeting">
      <input type="hidden" name="event" value="{{.ID}}">
      <input type="hidden" name="target" value="{{.Stamp}}">
      <input type="hidden" name="confirmed" value="true">
      <h3>Изменить проект встречи</h3><p>{{.Title}} · {{.Text}}</p>
      <label>Проект<select name="project" data-project="{{.Project}}"></select></label>
      {{if .Children}}<strong>Перенести вместе со встречей</strong>
        {{range .Children}}<label><input type="checkbox" checked name="{{.ID}}" value="true"> {{.Caption}} · {{.Title}}</label>{{end}}
        <small>Связи сохранятся. Неотмеченные документы останутся в прежнем проекте.</small>
      {{end}}
      <div><button type="button" class="action" data-day-close>Отмена</button><button type="submit" class="action primary">Перенести</button></div>
    </form>
  </dialog>{{end}}
</div>
{{end}}
{{define "day-view"}}
<div class="day-layout">
  <template class="day-projects"><option value="">Общий</option>{{range .Projects}}<option value="{{.Addr}}">{{.Name}}</option>{{end}}</template>
  <section class="day-list">
    <div class="day-top"><h2>{{.Title}}</h2><button class="action primary" {{attrs .Add}}>＋ Задача</button></div>
    <p class="day-date">{{.Date}}</p>
    {{template "quick-task"}}
    <div class="day-top"><h3>Задачи <small>{{len .Tasks}}</small></h3>{{if gt (len .Tasks) 1}}<button data-day-sort type="button" aria-label="Изменить сортировку задач">⇅ По времени</button>{{end}}</div>
    <div class="day-active">{{range .Tasks}}{{template "day-task" .}}{{else}}<p class="day-empty">На этот день задач нет</p>{{end}}</div>
    {{if .Closed}}<details class="day-closed"><summary>{{.ClosedTitle}} · {{len .Closed}}</summary>{{range .Closed}}{{template "day-task" .}}{{end}}</details>{{end}}
    {{with .Conflict}}<aside class="day-advice"><strong>✦ Сёма</strong><p>«{{.Title}}» пересекается с событием в другом календаре.</p><a href="#screen={{.GoTo}}">Открыть событие</a><button type="button" data-day-dismiss>Оставить как есть</button></aside>{{end}}
  </section>
  <section class="day-overview">
    <div class="day-top"><h2>Общий обзор</h2><div>{{range .Week.Buttons}}<button type="button" aria-label="{{if eq .Name "‹"}}Предыдущая неделя{{else if eq .Name "›"}}Следующая неделя{{else}}{{.Name}}{{end}}" {{attrs .}}>{{if eq .Name "Сегодня"}}{{icon "calendar" "icon-16"}}{{else}}{{.Name}}{{end}}</button>{{end}}</div></div>
    <nav class="day-week" aria-label="Выбор дня">
      {{$chosen := .Week.ID}}
      {{range .Week.Children}}<a href="#screen={{.GoTo}}"{{if eq .ID $chosen}} aria-current="date"{{end}}><span>{{.Title}}</span><time datetime="{{.ID}}">{{.Text}}</time></a>{{end}}
    </nav>
    {{if .Notice}}<p class="day-empty">{{.Notice}}</p>{{end}}
    <div class="day-sources">
      <button data-source="work" aria-pressed="true" type="button">{{icon "checklist" "icon-16"}}Рабочий<small>Задачи, Вики, проекты</small></button>
      <button data-source="mail" aria-pressed="true" type="button">{{icon "envelope" "icon-16"}}Почтовый<small>Встречи из почты</small></button>
    </div>
    <div class="day-hours" data-day="{{.Week.ID}}" data-now="{{.Clock}}">
      {{range .Hours}}<div class="day-hour" data-clock="{{.Label}}">
        <span>{{.Label}}</span>
        <div class="day-work">{{range .Work}}{{template "day-event" .}}{{end}}</div>
        <div class="day-mail">{{range .Mail}}{{template "day-event" .}}{{end}}</div>
      </div>{{end}}
    </div>
  </section>
</div>
{{end}}`
