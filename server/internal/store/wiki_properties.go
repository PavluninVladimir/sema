package store

import (
	"database/sql"
	"fmt"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// В истории может отсутствовать самая первая версия импортированной страницы.
const wikiCreated = "COALESCE((SELECT stamp FROM wiki_history WHERE page=wiki_pages.id AND version=1),0)"

// Разбираем только начальный блок. Исходник хранится без пересериализации.
func wikiProperties(body string, types ...map[string]string) (map[string][]string, int, error) {
	first, rest, ok := strings.Cut(body, "\n")
	if !ok || strings.TrimSuffix(first, "\r") != "---" {
		return nil, 0, nil
	}
	for tail := rest; ; {
		line, next, more := strings.Cut(tail, "\n")
		if strings.TrimSuffix(line, "\r") == "---" {
			raw := rest[:len(rest)-len(tail)]
			var doc yaml.Node
			if err := yaml.Unmarshal([]byte(raw), &doc); err != nil {
				return nil, 0, fmt.Errorf("Свойства YAML (после первой строки): %w", err)
			}
			end := len(body) - len(next)
			if len(doc.Content) == 0 {
				return nil, end, nil
			}
			root := doc.Content[0]
			if root.Kind != yaml.MappingNode {
				return nil, 0, fmt.Errorf("Свойства должны быть парами «имя — значение»")
			}
			if err := validatePropertyNode(root, 0); err != nil {
				return nil, 0, err
			}
			props := map[string][]string{}
			for i := 0; i < len(root.Content); i += 2 {
				key, val := root.Content[i].Value, root.Content[i+1]
				if len(types) > 0 {
					if kind := wikiKind(key, val); kind != "" {
						types[0][key] = kind
					}
				}
				if val.Kind == yaml.ScalarNode {
					props[key] = []string{val.Value}
				} else if val.Kind == yaml.SequenceNode {
					props[key] = []string{}
					for _, v := range val.Content {
						if v.Kind == yaml.ScalarNode {
							props[key] = append(props[key], v.Value)
						}
					}
				}
			}
			return props, end, nil
		}
		if !more {
			break
		}
		tail = next
	}
	// Отдельная горизонтальная черта в начале обычного Markdown допустима.
	if key, _, pair := strings.Cut(strings.SplitN(rest, "\n", 2)[0], ":"); pair && strings.TrimSpace(key) != "" {
		return nil, 0, fmt.Errorf("Свойства со строки 1 не закрыты разделителем ---")
	}
	return nil, 0, nil
}

func validatePropertyNode(n *yaml.Node, depth int) error {
	if depth > 16 || n.Kind == yaml.AliasNode || n.Anchor != "" || n.Style&yaml.TaggedStyle != 0 {
		return fmt.Errorf("Недопустимая конструкция YAML в строке %d", n.Line+1)
	}
	if n.Kind == yaml.MappingNode {
		seen := map[string]bool{}
		for i := 0; i < len(n.Content); i += 2 {
			k := n.Content[i]
			key := strings.TrimSpace(k.Value)
			if k.Kind != yaml.ScalarNode || key == "" || seen[key] || key == "__proto__" || key == "constructor" || key == "prototype" || key == "<<" {
				return fmt.Errorf("Проверьте имя свойства в строке %d", k.Line+1)
			}
			seen[key] = true
		}
	}
	for _, v := range n.Content {
		if err := validatePropertyNode(v, depth+1); err != nil {
			return err
		}
	}
	return nil
}

func WikiContent(body string) string {
	_, start, _ := wikiProperties(body)
	return body[start:]
}

// Для пустых значений тип может быть ещё неизвестен. Дату без времени
// сравниваем как календарный день независимо от часового пояса устройства.
func wikiKind(key string, v *yaml.Node) string {
	switch v.Kind {
	case yaml.SequenceNode:
		if key == "tags" {
			return "tags"
		}
		return "list"
	case yaml.ScalarNode:
		switch v.ShortTag() {
		case "!!bool":
			return "checkbox"
		case "!!int", "!!float":
			return "number"
		}
		if v.Value == "" {
			return ""
		}
		if _, err := time.Parse(time.DateOnly, v.Value); err == nil {
			return "date"
		}
		for _, layout := range []string{"2006-01-02T15:04", "2006-01-02T15:04:05", time.RFC3339Nano} {
			if _, err := time.Parse(layout, v.Value); err == nil {
				return "datetime-local"
			}
		}
		return "text"
	}
	return ""
}

// Проверка внутри транзакции закрывает гонку между двумя клиентами.
// Старые разнородные поля не препятствуют правке текста или другого поля.
func checkWikiKinds(tx *sql.Tx, p WikiPage) error {
	types := map[string]string{}
	if _, _, err := wikiProperties(p.Body, types); err != nil {
		return err
	}
	if len(types) == 0 {
		return nil
	}
	if p.Version > 0 {
		var old, project string
		err := tx.QueryRow("SELECT body,project FROM wiki_pages WHERE id=? AND version=?", p.ID, p.Version).Scan(&old, &project)
		if err == sql.ErrNoRows {
			return ErrWikiConflict
		}
		if err != nil {
			return err
		}
		if project == p.Project {
			previous := map[string]string{}
			_, _, _ = wikiProperties(old, previous)
			for k, v := range types {
				if previous[k] == v {
					delete(types, k)
				}
			}
		}
	}
	if len(types) == 0 {
		return nil
	}
	rows, err := tx.Query("SELECT title,body FROM wiki_pages WHERE project=? AND id<>? AND substr(body,1,3)='---' ORDER BY id", p.Project, p.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	labels := map[string]string{"list": "список", "text": "текст", "tags": "теги", "number": "число", "checkbox": "флажок", "date": "дата", "datetime-local": "дата и время"}
	for rows.Next() {
		var title, body string
		if err = rows.Scan(&title, &body); err != nil {
			return err
		}
		existing := map[string]string{}
		if _, _, e := wikiProperties(body, existing); e != nil {
			continue
		}
		for k, v := range types {
			if other := existing[k]; other != "" && v != "" && other != v {
				return fmt.Errorf("Свойство «%s» на странице «%s» имеет тип «%s». Выберите этот тип или другое имя.", k, title, labels[other])
			}
		}
	}
	return rows.Err()
}
