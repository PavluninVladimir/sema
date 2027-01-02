package api

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/PavluninVladimir/sema/server/internal/web"
)

func dayColor(key string) string {
	switch key {
	case "blue":
		return "#2964e8"
	case "red":
		return "#d54652"
	case "purple":
		return "#8054cc"
	case "green":
		return "#13886b"
	case "gold":
		return "#b76515"
	case "pink":
		return "#c53d90"
	}
	if len(key) == 7 && key[0] == '#' && validProjectColor(key) {
		return key
	}
	return "#747b88"
}

func clockMinutes(s string) int {
	if len(s) < 5 || s[2] != ':' {
		return -1
	}
	h, e := strconv.Atoi(s[:2])
	m, err := strconv.Atoi(s[3:5])
	if e != nil || err != nil || h < 0 || h > 24 || m < 0 || m >= 60 || h == 24 && m != 0 {
		return -1
	}
	return h*60 + m
}

// Собираем обе колонки по общей шкале. Одновременные встречи не перекрывают ссылки.
func dayTimeline(day *web.DayView, schedule Component) {
	start, end, _ := strings.Cut(schedule.Meta, "-")
	lo, hi := clockMinutes(start), clockMinutes(end)
	if lo < 0 || hi <= lo {
		lo, hi = 540, 1080
	}
	first, last := lo/60, (hi+59)/60
	var hours [25]web.DayHour
	var busy [2][1440]bool
	for _, row := range schedule.Children {
		if len(row.Actions) == 0 {
			continue
		}
		item := web.DayEvent{Block: web.Block{ID: row.ID, Title: row.Title, Text: row.Text, Caption: row.Caption, Tone: dayColor(row.Tint), GoTo: row.Actions[0].Target}}
		if len(row.Menu) > 0 && row.Menu[0].Action == "desk_transfer_meeting" {
			item.Stamp = row.Menu[0].Target
			item.Project = row.Badge
			for _, o := range row.Children {
				item.Children = append(item.Children, web.Block{ID: o.ID, Title: o.Title, Caption: o.Caption})
			}
		}
		a, b, _ := strings.Cut(row.Text, "–")
		from, to := clockMinutes(a), clockMinutes(b)
		hour := 24
		if from >= 0 && from < 1440 && row.Style != "all-day" {
			hour = from / 60
			first = min(first, hour)
			if to <= from {
				to = from + 1
			}
			last = max(last, (to+59)/60)
			col := 0
			if row.Role == "mail" {
				col = 1
			}
			if row.Style != "signal" {
				for minute := from; minute < to; minute++ {
					if busy[1-col][minute] && day.Conflict == nil {
						copy := item.Block
						day.Conflict = &copy
					}
					busy[col][minute] = true
				}
			}
		}
		slot := &hours[hour]
		if from >= 0 && hour < 24 && ((row.Role == "mail" && len(slot.Mail) == 0) || (row.Role != "mail" && len(slot.Work) == 0)) {
			item.Meta = strconv.Itoa(from % 60 * 52 / 60)
		}
		if row.Style == "signal" {
			item.Style = "signal"
		}
		if row.Role == "mail" {
			slot.Mail = append(slot.Mail, item)
		} else {
			slot.Work = append(slot.Work, item)
		}
	}
	if len(hours[24].Work)+len(hours[24].Mail) > 0 {
		hours[24].Label = "Весь день"
		day.Hours = append(day.Hours, hours[24])
	}
	for i := first; i < last; i++ {
		hours[i].Label = fmt.Sprintf("%02d:00", i)
		day.Hours = append(day.Hours, hours[i])
	}
}

func projectWebDay(d *Document, screen *web.Screen) {
	if !d.pwaLive || !strings.HasPrefix(d.Screen, todayScreen) || len(d.ToolbarActions) == 0 {
		return
	}
	v := &web.DayView{Title: d.Heading, Date: d.Subheading, Add: toButton(d.ToolbarActions[0])}
	for _, part := range d.Components {
		switch part.Style {
		case "today-week":
			v.Week = toBlock(part)
		case "today-schedule":
			v.Notice = part.Subtitle
			v.Clock = part.Text
			dayTimeline(v, part)
		case "today-open", "today-done":
			var tasks []web.Block
			for _, row := range part.Children {
				if len(row.Actions) < 2 {
					continue
				}
				task := web.Block{Title: row.Title, Meta: row.Meta, Caption: row.Caption, Tone: dayColor(row.Tint), GoTo: row.Actions[0].Target, Buttons: []web.Button{toButton(row.Actions[1])}}
				for _, a := range row.Actions[2:] {
					if a.Action == "$goto" {
						task.Links = append(task.Links, toButton(a))
					}
				}
				tasks = append(tasks, task)
			}
			if part.Style == "today-open" {
				slices.SortStableFunc(tasks, func(a, b web.Block) int {
					if (a.Meta == "") != (b.Meta == "") {
						if a.Meta == "" {
							return 1
						}
						return -1
					}
					return strings.Compare(a.Meta, b.Meta)
				})
				v.Tasks = tasks
			} else {
				v.Closed = tasks
				v.ClosedTitle = part.Title
			}
		default:
			return // Сохранить сообщение об ошибке или подтверждение над формой.
		}
	}
	if v.Week.ID == "" {
		return
	}
	for i := range screen.Panel {
		item := &screen.Panel[i]
		switch item.Addr {
		case todayScreen:
			item.Count = strconv.Itoa(len(v.Tasks))
			item.Icon = "desk-sun-moon"
		case personalScreen:
			item.Icon = "checklist"
		case wikiScreen:
			item.Icon = "desk-book-open"
		case hub + "board":
			item.Icon = "desk-blocks"
		default:
			if strings.HasPrefix(item.Addr, personalScreen+"@") {
				v.Projects = append(v.Projects, web.Item{Addr: strings.TrimPrefix(item.Addr, personalScreen+"@"), Name: item.Name})
				item.Tint = dayColor(item.Count)
				item.Count = ""
				item.Icon = "folder"
			} else if item.Group == "Календари" {
				item.Icon = "calendar"
			}
		}
	}
	screen.Day = v
	screen.Buttons = nil
	screen.Subheading = ""
	screen.Here = d.Heading
	screen.Breadcrumb = []web.Button{toButton(workGo(personalScreen, "Задачи и Вики"))}
}
