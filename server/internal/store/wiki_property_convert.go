package store

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

func wikiBatchKey(k string) bool {
	switch k {
	case "tags", "aliases", "Шаблон", "Тип", "":
		return false
	}
	return strings.TrimSpace(k) == k
}
func wikiBatchKind(k string) bool {
	switch k {
	case "text", "number", "checkbox", "list", "date", "datetime-local":
		return true
	}
	return false
}

func wikiValueAs(values []string, kind string) (string, error) {
	quote := func(v any) string { b, _ := json.Marshal(v); return string(b) }
	if kind == "list" {
		return quote(values), nil
	}
	if len(values) != 1 {
		return "", fmt.Errorf("Для преобразования требуется одно значение.")
	}
	value := values[0]
	v := strings.TrimSpace(value)
	switch kind {
	case "text":
		// wikiKind распознаёт даты даже в кавычках. Показываем смену формата.
		if d, e := time.Parse(time.DateOnly, value); e == nil {
			value = d.Format("02.01.2006")
		}
		if strings.Contains(value, "T") && wikiKind("", &yaml.Node{Kind: yaml.ScalarNode, Value: value}) == "datetime-local" {
			value = strings.Replace(value, "T", " ", 1)
		}
		return quote(value), nil
	case "number":
		n, e := strconv.ParseFloat(v, 64)
		if e == nil && json.Valid([]byte(v)) && math.Abs(n) <= 9007199254740991 {
			return v, nil
		}
	case "checkbox":
		switch strings.ToLower(v) {
		case "true", "1", "да":
			return "true", nil
		case "false", "0", "нет":
			return "false", nil
		}
	case "date":
		for _, layout := range []string{"02.01.2006", time.DateOnly, "2006-01-02T15:04", "2006-01-02T15:04:05"} {
			if d, e := time.Parse(layout, v); e == nil && d.Hour() == 0 && d.Minute() == 0 && d.Second() == 0 && d.Nanosecond() == 0 {
				return quote(d.Format(time.DateOnly)), nil
			}
		}
	case "datetime-local":
		for _, layout := range []string{time.DateOnly, "02.01.2006", "2006-01-02 15:04", "2006-01-02 15:04:05", "2006-01-02T15:04", "2006-01-02T15:04:05"} {
			if d, e := time.Parse(layout, v); e == nil && d.Nanosecond() == 0 {
				return quote(d.Format("2006-01-02T15:04:05")), nil
			}
		}
	}
	return "", fmt.Errorf("Значение не подходит для выбранного типа.")
}

// Заменяем только лексему значения, сохраняя оформление остальных полей,
// комментарии, переводы строк и весь Markdown после закрывающего разделителя.
func wikiBatchConvert(body, key, kind string, row *WikiTypeRow) (string, bool) {
	types := map[string]string{}
	props, end, err := wikiProperties(body, types)
	if err != nil && strings.Contains(body, key) {
		row.Problem = "Проверьте YAML в исходнике."
		return "", true
	}
	values, found := props[key]
	if !found && (end == 0 || !strings.Contains(body[:end], key)) {
		return body, false
	}
	row.Kind = types[key]
	before, _ := json.Marshal(values)
	row.Before = string(before)
	if row.Kind == kind {
		row.After = row.Before
		return body, true
	}
	fail := func(message string) (string, bool) { row.Problem = message; return "", true }
	lines := strings.SplitAfter(body[:end], "\n")
	var doc yaml.Node
	if len(lines) < 3 || yaml.Unmarshal([]byte(strings.Join(lines[1:len(lines)-1], "")), &doc) != nil || len(doc.Content) == 0 {
		return fail("Проверьте YAML в исходнике.")
	}
	root := doc.Content[0]
	var value *yaml.Node
	for i := 0; i < len(root.Content); i += 2 {
		if root.Content[i].Value == key {
			value = root.Content[i+1]
			break
		}
	}
	if value == nil {
		return body, false
	}
	if root.Style&yaml.FlowStyle != 0 {
		return fail("Измените компактное описание свойств вручную.")
	}
	if value.Line >= len(lines)-1 {
		return fail("Проверьте значение в исходнике.")
	}
	last := value
	if value.Kind == yaml.SequenceNode {
		for _, child := range value.Content {
			if child.Kind != yaml.ScalarNode || child.HeadComment != "" || child.FootComment != "" || child.LineComment != "" {
				return fail("Измените сложный список вручную.")
			}
			last = child
		}
	}
	if value.Kind != yaml.ScalarNode && value.Kind != yaml.SequenceNode || last.Line >= len(lines)-1 || value.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0 {
		return fail("Измените сложное значение вручную.")
	}
	startLine := []rune(lines[value.Line])
	if value.Column < 1 || value.Column > len(startLine)+1 {
		return fail("Проверьте положение значения.")
	}
	start := len(strings.Join(lines[:value.Line], "")) + len(string(startLine[:value.Column-1]))
	tail := strings.TrimRight(lines[last.Line], " \t\r\n")
	if value.LineComment != "" {
		tail = strings.TrimRight(strings.TrimSuffix(tail, value.LineComment), " \t")
	}
	stop := len(strings.Join(lines[:last.Line], "")) + len(tail)
	if stop <= start {
		return fail("Заполните пустое значение вручную.")
	}
	row.Before = body[start:stop]
	replacement, e := wikiValueAs(values, kind)
	if e != nil {
		return fail(e.Error())
	}
	row.After = replacement
	next := body[:start] + replacement + body[stop:]
	if len(next) > 128<<10 {
		return fail("После преобразования страница превысит 128 КиБ.")
	}
	changed := map[string]string{}
	after, n, e := wikiProperties(next, changed)
	if e != nil || changed[key] != kind || next[n:] != body[end:] {
		return fail("Не удалось безопасно заменить значение.")
	}
	delete(props, key)
	delete(after, key)
	if !reflect.DeepEqual(props, after) {
		return fail("Преобразование затронет другие свойства.")
	}
	return next, true
}
