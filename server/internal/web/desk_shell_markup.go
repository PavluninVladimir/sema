package web

const deskShellTemplate = `
{{define "desk-navigation"}}
<div class="desk-navigation">
  <nav class="desk-rail" aria-label="Основные разделы Сёмы">
    {{if .Settings}}<button type="button" class="desk-rail-button desk-space" data-desk-space data-centre-owner="{{.Owner}}"{{if .Agenda}} data-centre-has-agenda{{end}}
      aria-controls="desk-settings" aria-expanded="false" aria-label="Пространства и профили" title="Пространства и профили{{if .Owner}} · {{.Owner}}{{end}}">
      <span aria-hidden="true">{{if .Owner}}{{firstLetter .Owner}}{{else}}С{{end}}</span>
    </button>{{end}}
    {{if .Toggle}}<button type="button" class="desk-rail-button desk-menu-toggle" data-desk-menu-toggle
      title="Скрыть боковое меню" aria-label="Скрыть боковое меню" aria-expanded="true">
      <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" aria-hidden="true"><path d="M2.5 4.5h11m-11 3.5h11m-11 3.5h11"/></svg>
    </button>{{else}}<div class="desk-rail-spacer" aria-hidden="true"></div>{{end}}
    <div class="desk-rail-scroll">
      {{range .Roots}}{{template "desk-rail-link" .}}{{end}}
    </div>
    <div class="desk-rail-foot">
      {{template "desk-theme" .}}
      {{with .Settings}}{{template "desk-rail-link" .}}{{end}}
      {{with .Bell}}{{template "desk-rail-link" .}}{{end}}
    </div>
  </nav>
  {{if or .Context .Add}}
  <nav id="desk-context" class="desk-context" aria-label="{{.Title}}" data-desk-collapsible>
    <div class="desk-context-header">
      <span title="{{.Title}}">{{.Title}}</span>
      {{with .Add}}<button type="button" class="desk-rail-button" title="{{.Name}}" aria-label="{{.Name}}" {{attrs .}}>
        <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" aria-hidden="true"><path d="M8 3v10M3 8h10"/></svg>
      </button>{{end}}
    </div>
    <div class="desk-context-scroll">{{range .Context}}{{template "desk-context-item" .}}{{end}}</div>
    {{if .Footer}}<div class="desk-context-footer">
      {{range .Footer}}<span>{{.Text}}</span>{{if .Fraction}}<progress value="{{.Fraction}}" max="1" aria-label="{{.Text}}"></progress>{{end}}{{end}}
    </div>{{end}}
  </nav>
  {{end}}
</div>
{{end}}

{{define "desk-rail-link"}}
<a href="#screen={{.Route}}" class="desk-rail-button{{if .Selected}} selected{{end}}" data-desk-root="{{.Family}}"
   aria-label="{{.Name}}{{if .Count}} · {{.Count}}{{end}}" title="{{.Name}}{{if .Count}} · {{.Count}}{{end}}"
   {{if .Selected}}aria-current="page"{{end}}
   hx-get="/ui?screen={{.Route | urlquery}}" hx-target="#window" hx-swap="innerHTML">
   {{icon (deskRailIcon .) "desk-rail-icon"}}
   {{if and (eq .Family "notifications") .Count}}<span class="desk-rail-count" aria-hidden="true">{{.Count}}</span>{{end}}
</a>
{{end}}

{{define "desk-context-item"}}
  {{if .IsNode}}
    <details class="desk-context-group" data-desk-context-key="{{.Key}}"{{if .Open}} open{{end}}>
      <summary class="desk-context-summary"><span>{{.Name}}</span>{{if .Count}}<span class="desk-context-count">{{.Count}}</span>{{end}}</summary>
      {{if .Go}}<a href="#screen={{.Go}}" class="desk-context-link desk-context-overview"
        hx-get="/ui?screen={{.Go | urlquery}}" hx-target="#window" hx-swap="innerHTML">{{.Name}}</a>{{end}}
      <div class="desk-context-subtree">{{range .Children}}{{template "desk-context-item" .}}{{end}}</div>
    </details>
  {{else}}
    <a class="desk-context-link{{if .Selected}} selected{{end}}" href="#screen={{.Addr}}"
       {{if .Selected}}aria-current="page"{{end}} title="{{.Name}}"
       hx-get="/ui?screen={{.Addr | urlquery}}" hx-target="#window" hx-swap="innerHTML">
       {{if hasIcon .Icon}}{{icon .Icon "desk-context-icon"}}{{end}}
       <span>{{.Name}}</span>{{if .Count}}<span class="desk-context-count">{{.Count}}</span>{{end}}
    </a>
  {{end}}
{{end}}

{{define "desk-theme"}}
<details class="desk-theme" data-desk-theme-menu>
  <summary class="desk-rail-button" title="Тема оформления" aria-label="Тема оформления">
    <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" aria-hidden="true"><path d="M14 9.4A5.9 5.9 0 0 1 6.6 2 6 6 0 1 0 14 9.4ZM11 2.5v3m-1.5-1.5h3"/></svg>
  </summary>
  <div class="desk-theme-options" role="group" aria-label="Тема оформления">
    <button type="button" data-desk-theme-choice="system" aria-pressed="true">Как в системе</button>
    <button type="button" data-desk-theme-choice="light" aria-pressed="false">Светлая</button>
    <button type="button" data-desk-theme-choice="dark" aria-pressed="false">Тёмная</button>
    <button type="button" data-desk-theme-choice="night" aria-pressed="false">Ночная</button>
  </div>
</details>
{{end}}
`
