package web

const deskShellTemplate = `
{{define "desk-navigation"}}
{{with deskNav .}}
<div class="desk-navigation">
  <nav class="desk-rail" aria-label="Основные разделы Сёмы">
    {{if .Settings}}<button type="button" class="desk-rail-button desk-space" data-desk-space data-centre-owner="{{.Owner}}"{{if .Agenda}} data-centre-has-agenda{{end}}
      aria-controls="desk-settings" aria-expanded="false" aria-label="Пространства и профили" title="Пространства и профили{{if .Owner}} · {{.Owner}}{{end}}">
      <span aria-hidden="true">{{if .Owner}}{{firstLetter .Owner}}{{else}}С{{end}}</span>
    </button>{{end}}
    {{if .Toggle}}<button type="button" class="desk-rail-button desk-menu-toggle" data-desk-menu-toggle
      title="Скрыть боковое меню" aria-label="Скрыть боковое меню" aria-expanded="true">
      {{icon "desk-menu" "desk-rail-icon"}}
    </button>{{else}}
      {{if .Calendar}}<button type="button" class="desk-rail-button desk-menu-toggle" data-calendar-rail-toggle hidden
        title="Панель календарей и приглашений" aria-label="Панель календарей и приглашений" aria-controls="cp-calendar-sources">
        {{icon "desk-menu" "desk-rail-icon"}}
      </button>{{end}}
      <div class="desk-rail-spacer" aria-hidden="true"></div>
    {{end}}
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
  {{$mail := or (eq $.PanelKind "mail") (deskAddress $.Addr "mail-client:folders") (deskAddress $.Addr "mail-client:folder") (deskAddress $.Addr "mail-client:letter") (deskAddress $.Addr "mail-client:drafts") (deskAddress $.Addr "mail-client:sent")}}
  <nav id="desk-context" class="desk-context{{if $mail}} desk-mail-context{{end}}" aria-label="{{.Title}}" data-desk-collapsible>
    <div class="desk-context-header">
      {{if $mail}}<span class="desk-mail-context-icon" aria-hidden="true">С</span>{{end}}
      <span title="{{.Title}}">{{.Title}}</span>
      {{if $mail}}<button type="button" class="desk-mail-context-chevron action" data-mail-folders
        aria-controls="desk-mail-folders" aria-expanded="true" aria-label="Свернуть ящики" title="Свернуть ящики">⌄</button>{{end}}
      {{if not $mail}}{{with .Add}}<button type="button" class="desk-rail-button" title="{{.Name}}" aria-label="{{.Name}}" {{attrs .}}>
        {{icon "desk-plus" "desk-rail-icon"}}
      </button>{{end}}{{end}}
    </div>
    {{if $mail}}
      {{$compose := .Add}}
      {{$custom := false}}
      {{range $.Buttons}}{{if and (eq .Action "$goto") (deskAddress .Target "mail-client:new")}}
        <div class="desk-mail-context-compose">{{template "mail-compose-launch" .}}</div>{{$custom = true}}
      {{end}}{{end}}
      {{if not $custom}}{{with $compose}}<div class="desk-mail-context-compose">{{template "mail-compose-launch" .}}</div>{{end}}{{end}}
    {{end}}
    <div class="desk-context-scroll"{{if $mail}} id="desk-mail-folders"{{end}}>{{range .Context}}{{template "desk-context-item" .}}{{end}}</div>
    {{if .Footer}}<div class="desk-context-footer">
      {{range .Footer}}<span>{{.Text}}</span>{{if .Fraction}}<progress value="{{.Fraction}}" max="1" aria-label="{{.Text}}"></progress>{{end}}{{end}}
    </div>{{end}}
  </nav>
  {{end}}
</div>
{{end}}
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
    {{if eq .Addr "mail-client:drafts"}}<div class="desk-mail-local-label">На компьютере</div>{{end}}
    <a class="desk-context-link{{if .Selected}} selected{{end}}" href="#screen={{.Addr}}"
       {{if .Selected}}aria-current="page"{{end}} title="{{.Name}}"
       hx-get="/ui?screen={{.Addr | urlquery}}" hx-target="#window" hx-swap="innerHTML">
       {{if eq .Addr "mail-client:folders"}}{{icon "desk-folder" "desk-context-icon"}}
       {{else if eq .Addr "mail-client:drafts"}}{{icon "desk-file" "desk-context-icon"}}
       {{else if eq .Addr "mail-client:sent"}}{{icon "desk-send" "desk-context-icon"}}
       {{else if hasIcon .Icon}}{{icon .Icon "desk-context-icon"}}{{end}}
       <span>{{if eq .Addr "mail-client:folders"}}Все папки{{else}}{{.Name}}{{end}}</span>{{if .Count}}<span class="desk-context-count">{{.Count}}</span>{{end}}
    </a>
  {{end}}
{{end}}

{{define "desk-theme"}}
<details class="desk-theme" data-desk-theme-menu>
  <summary class="desk-rail-button" title="Тема оформления" aria-label="Тема оформления">
    {{icon "desk-sun-moon" "desk-rail-icon"}}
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
