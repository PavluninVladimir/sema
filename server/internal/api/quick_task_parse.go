package api

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

type quickTask struct {
	Title       string   `json:"title"`
	Due         string   `json:"due"`
	Time        string   `json:"time"`
	Zone        string   `json:"zone"`
	Project     string   `json:"project"`
	ProjectName string   `json:"projectName"`
	Priority    int      `json:"priority"`
	Tags        []string `json:"tags"`
	Screen      string   `json:"screen"`
	Token       string   `json:"token"`
	Saved       bool     `json:"saved"`
	ID          string   `json:"id"`
}

var (
	quickWords = regexp.MustCompile(`[@#]"[^"]+"|\S+`)
	quickClock = regexp.MustCompile(`^[0-9]{1,2}:[0-9]{2}(:[0-9]{2})?$`)
	quickISO   = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`)
	quickDMY   = regexp.MustCompile(`^[0-9]{2}\.[0-9]{2}\.[0-9]{4}$`)
	quickTag   = regexp.MustCompile(`^[\pL\pN_][\pL\pM\pN_/-]*$`)
)

func quickContext(screen string, now time.Time) (string, string, error) {
	invalid := errors.New("Откройте список задач или «Сегодня» заново.")
	if screen == todayScreen {
		return "", now.Format(time.DateOnly), nil
	}
	if day, ok := strings.CutPrefix(screen, todayScreen+":"); ok && todayReturn(screen) == screen {
		return "", day, nil
	}
	base, project, scoped := strings.Cut(screen, "@")
	if scoped && (project == "" || strings.Contains(project, "@")) {
		return "", "", invalid
	}
	switch base {
	case personalScreen, personalScreen + "~working", personalScreen + "~done", hub + "list":
	default:
		token, ok := strings.CutPrefix(base, hub+"list:")
		var filters map[string]string
		if !ok || parseWorkToken(token, &filters) != nil || filters == nil || validateWorkDates(filters) != nil {
			return "", "", invalid
		}
	}
	return project, "", nil
}

func quickProject(key string, projects []store.PersonalProject) (string, error) {
	var found string
	for _, project := range projects {
		if strings.EqualFold(key, project.Name) || project.Code != "" && strings.EqualFold(key, project.Code) {
			if found != "" {
				return "", fmt.Errorf("Есть несколько проектов «%s». Укажите код проекта через @.", key)
			}
			found = project.ID
		}
	}
	return found, nil
}

func quickDate(word string, now time.Time) (string, error) {
	var offset int
	switch word {
	case "сегодня":
	case "завтра":
		offset = 1
	case "послезавтра":
		offset = 2
	default:
		format := time.DateOnly
		if quickDMY.MatchString(word) {
			format = "02.01.2006"
		} else if !quickISO.MatchString(word) {
			return "", nil
		}
		d, err := time.Parse(format, word)
		if err != nil {
			return "", errors.New("Проверьте дату задачи.")
		}
		return d.Format(time.DateOnly), nil
	}
	return now.AddDate(0, 0, offset).Format(time.DateOnly), nil
}

func parseQuickTask(screen, text string, projects []store.PersonalProject, now time.Time) (quickTask, error) {
	q := quickTask{Screen: screen, Zone: now.Location().String(), Tags: []string{}, Priority: 2, ProjectName: "Без проекта"}
	if strings.ContainsAny(text, "\r\n\x00") || utf8.RuneCountInString(text) > 1000 {
		return q, errors.New("Введите одну строку до 1000 символов.")
	}
	scope, day, err := quickContext(screen, now)
	if err != nil {
		return q, err
	}
	names := map[string]string{"": q.ProjectName}
	for _, p := range projects {
		names[p.ID] = p.Name
	}
	if _, ok := names[scope]; !ok {
		return q, errors.New("Проект списка не найден. Обновите список.")
	}
	var title []string
	var priority bool
	seen := map[string]bool{}
	words := quickWords.FindAllString(text, -1)
	for i, word := range words {
		lower := strings.ToLower(word)
		date, e := quickDate(lower, now)
		if e != nil {
			return q, e
		}
		switch {
		case date != "":
			if q.Due != "" && q.Due != date {
				return q, errors.New("Укажите один срок задачи.")
			}
			if i > 0 && strings.EqualFold(words[i-1], "на") && len(title) > 1 {
				title = title[:len(title)-1]
			}
			q.Due = date
		case lower == "в" && i+1 < len(words) && quickClock.MatchString(words[i+1]):
			continue
		case quickClock.MatchString(word):
			if q.Time != "" {
				return q, errors.New("Укажите одно время уведомления.")
			}
			if word[1] == ':' {
				word = "0" + word
			}
			layout := "15:04"
			if len(word) == 8 {
				layout = "15:04:05"
			}
			if _, err := time.Parse(layout, word); err != nil {
				return q, errors.New("Проверьте время уведомления.")
			}
			q.Time = word
		case len(lower) == 2 && (lower[0] == '!' || lower[0] == 'p') && lower[1] >= '1' && lower[1] <= '3':
			value := 4 - int(lower[1]-'0')
			if priority && value != q.Priority {
				return q, errors.New("Укажите один приоритет от P1 до P3.")
			}
			priority = true
			q.Priority = value
		case len(word) > 1 && (word[0] == '@' || word[0] == '#'):
			key := word[1:]
			if len(key) > 1 && key[0] == '"' && key[len(key)-1] == '"' {
				key = key[1 : len(key)-1]
			}
			id, e := quickProject(key, projects)
			if e != nil {
				return q, e
			}
			if id != "" {
				if q.Project != "" && q.Project != id {
					return q, errors.New("Укажите только один проект задачи.")
				}
				q.Project = id
			} else if word[0] == '@' {
				return q, fmt.Errorf("Проект «%s» не найден. Укажите его название или код.", key)
			} else if quickTag.MatchString(key) {
				if !seen[lower] {
					q.Tags = append(q.Tags, key)
					seen[lower] = true
				}
			} else {
				title = append(title, word)
			}
		default:
			title = append(title, word)
		}
	}
	q.Title = strings.Join(title, " ")
	if q.Title == "" {
		return q, errors.New("Введите название задачи.")
	}
	if q.Project == "" {
		q.Project = scope
	}
	q.ProjectName = names[q.Project]
	if q.Due == "" {
		q.Due = day
	}
	if q.Time != "" {
		if q.Due == "" {
			q.Due = now.Format(time.DateOnly)
			if q.Time <= now.Format("15:04:05") {
				q.Due = now.AddDate(0, 0, 1).Format(time.DateOnly)
			}
		}
		if _, err := q.signal(now); err != nil {
			return q, err
		}
	}
	return q, nil
}

func (q quickTask) signal(now time.Time) (*store.PersonalSignal, error) {
	if q.Time == "" {
		return nil, nil
	}
	raw := q.Due + " " + q.Time
	if len(q.Time) == 5 {
		raw += ":00"
	}
	const layout = "2006-01-02 15:04:05"
	at, err := time.ParseInLocation(layout, raw, now.Location())
	if err != nil || at.Format(layout) != raw {
		return nil, errors.New("Проверьте дату и время в выбранном часовом поясе.")
	}
	if !at.After(now) {
		return nil, errors.New("Укажите будущее время уведомления.")
	}
	return &store.PersonalSignal{At: at.Unix(), Mode: "system", Zone: q.Zone}, nil
}
