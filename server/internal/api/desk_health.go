package api

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// Записываем только имена обработчиков, без URL, ID писем и параметров запроса.
const deskHealthSettings = settingsSystem + "~monitor"
const sampleSize = 1024

type deskTimings struct {
	mu     sync.Mutex
	values [sampleSize]deskTiming
	next   int
}
type deskTiming struct {
	at      time.Time
	path    string
	elapsed time.Duration
}

func (d *deskTimings) record(v deskTiming) {
	d.mu.Lock()
	d.values[d.next] = v
	d.next = (d.next + 1) % sampleSize
	d.mu.Unlock()
}
func (s *Server) timedAPI(path string, handler http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		defer func() { s.deskAPI.record(deskTiming{time.Now(), path, time.Since(start)}) }()
		handler(w, r)
	}
}
func (d *deskTimings) summary(since time.Time) Component {
	d.mu.Lock()
	values := d.values
	d.mu.Unlock()
	rows := map[string][]time.Duration{}
	for _, v := range values {
		if v.path != "" && !v.at.Before(since) {
			rows[v.path] = append(rows[v.path], v.elapsed)
		}
	}
	table := Component{ID: "desk-api", Type: "table", Title: "Скорость API", Columns: []string{"Запрос", "Вызовы", "Медиана", "95-й процентиль", "Максимум"}}
	for _, name := range []string{"/api/ui", "/api/action", "/api/desk/assist"} {
		series := rows[name]
		n := len(series)
		if n == 0 {
			continue
		}
		sort.Slice(series, func(i, j int) bool { return series[i] < series[j] })
		med := series[n/2]
		if n%2 == 0 {
			med = series[n/2-1] + (med-series[n/2-1])/2
		}
		cell := func(v time.Duration) Cell {
			if v < time.Millisecond {
				return Cell{Text: "< 1 мс"}
			}
			return Cell{Text: fmt.Sprintf("%d мс", v.Milliseconds())}
		}
		table.Children = append(table.Children, Component{Type: "row", Subtitle: name, Cells: []Cell{{Text: fmt.Sprint(n)}, cell(med), cell(series[(95*n+99)/100-1]), cell(series[n-1])}})
	}
	if len(table.Children) == 0 {
		table.Children = []Component{{Type: "text", Text: "Пока нет завершённых запросов за выбранный период."}}
	}
	return table
}

// Интерфейс администратора собирает данные из тех же источников, что веб.
// Нативный дашборд отделён от настроек. Ссылки и действия остаются там же,
// где принимается решение. Данные не запрашиваются повторно.
func (s *Server) deskHealth(doc *Document, settings bool) {
	original := doc.Components
	doc.Components = nil
	add := func(c Component) { doc.Components = append(doc.Components, c) }
	if settings {
		doc.Heading = "Мониторинг и обслуживание"
		doc.Subheading = "Уведомления о состоянии, обновления, лимиты и действия по обнаруженным проблемам"
		doc.Filters = nil
		doc.ActiveFilter = ""
		doc.Status = nil
		add(Component{Type: "crumb", Actions: []Action{{Action: "$goto", Target: settingsSystem, Label: "‹ Система"}}})
	} else {
		doc.Subheading = fmt.Sprintf("Время обработки на сервере за выбранный период. Учитываются последние %d запросов с запуска.", sampleSize)
		since, _ := healthSince(doc.ActiveFilter)
		add(s.deskAPI.summary(since))
	}
	for _, c := range original {
		switch {
		case c.Type == "shelf":
			if settings {
				for i := range c.Children {
					if c.Children[i].Type == "" {
						c.Children[i].Type = "row"
					}
				}
				add(c)
			} else {
				block := Component{Type: "section", Title: "Состояние служб"}
				for _, v := range c.Children {
					block.Children = append(block.Children, Component{Type: "row", Subtitle: v.Subtitle, Title: v.Title, Text: v.Text, Caption: v.Caption, Level: v.Level, Badges: v.Badges})
				}
				add(block)
			}
		case c.ID == slowRequestsPart:
			if settings {
				continue
			}
			logs, err := s.eng.Store().RecentSlowRequests(100)
			block := Component{Type: "section", ID: "api-history", Title: "Долгие запросы"}
			since, _ := healthSince(doc.ActiveFilter)
			for _, r := range logs {
				if r.At.Before(since) {
					continue
				}
				block.Children = append(block.Children, Component{Type: "row", Subtitle: r.Section, Meta: r.At.Local().Format("02.01 15:04"), Caption: fmt.Sprintf("Сервер %d мс · база %d мс", r.ServerMS, r.SQLMS), Badge: fmt.Sprintf("%d мс", r.TotalMS)})
				if len(block.Children) >= 8 {
					break
				}
			}
			if err != nil {
				block.Children = []Component{{Type: "text", Text: "История запросов временно недоступна."}}
			} else if len(block.Children) == 0 {
				block.Children = []Component{{Type: "text", Text: "За период долгих запросов не было."}}
			}
			add(block)
		case c.Type == "form" || c.Type == "row" || strings.HasPrefix(c.Title, "Бюджеты") || c.Type == "button":
			if settings {
				add(c)
			}
		case c.Type == "text":
			if !settings && strings.HasPrefix(c.Text, "Версия ") {
				add(c)
			}
		case !settings:
			c.Title = strings.Replace(c.Title, "Кто сколько съел", "Расход по сервисам", 1)
			deskReadings(&c)
			add(c)
		}
	}
}
func deskReadings(c *Component) {
	c.Actions = nil
	c.Menu = nil
	c.Submit = nil
	c.Selects = nil
	c.Toggle = ""
	if c.Type == "" {
		c.Type = "row"
	}
	if c.Type == "section" && c.Lazy != "" {
		c.Lazy = ""
		c.Collapsed = false
	}
	out := c.Children[:0]
	for i := range c.Children {
		child := &c.Children[i]
		switch child.Type {
		case "button", "form", "picker", "actions":
			continue
		}
		deskReadings(child)
		out = append(out, *child)
	}
	c.Children = out
}
