package api

import (
	"encoding/json"
	"errors"
	"io"
	"strings"
	"unicode/utf8"
)

type projectField struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

func parseProjectFields(raw string) ([]projectField, error) {
	if len(raw) > 512<<10 || !utf8.ValidString(raw) {
		return nil, errors.New("Проверьте размер и кодировку дополнительных полей.")
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	var submitted []struct {
		Name  *string `json:"name"`
		Value *string `json:"value"`
	}
	if err := decoder.Decode(&submitted); err != nil || submitted == nil || decoder.Decode(new(any)) != io.EOF {
		return nil, errors.New("Передайте список дополнительных полей проекта.")
	}
	if len(submitted) > 30 {
		return nil, errors.New("В проекте может быть не более 30 дополнительных полей.")
	}
	fields := make([]projectField, 0, len(submitted))
	for _, pair := range submitted {
		if pair.Name == nil || pair.Value == nil {
			return nil, errors.New("Передайте название и значение каждого дополнительного поля.")
		}
		field := projectField{Name: strings.TrimSpace(*pair.Name), Value: strings.TrimSpace(*pair.Value)}
		if field.Name == "" || utf8.RuneCountInString(field.Name) > 80 {
			return nil, errors.New("Название дополнительного поля должно содержать от 1 до 80 символов.")
		}
		if utf8.RuneCountInString(field.Value) > 1000 {
			return nil, errors.New("Значение дополнительного поля должно содержать не более 1000 символов.")
		}
		for _, other := range fields {
			if strings.EqualFold(field.Name, other.Name) {
				return nil, errors.New("Названия дополнительных полей не должны повторяться.")
			}
		}
		fields = append(fields, field)
	}
	return fields, nil
}

func normalizeProjectFields(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	fields, err := parseProjectFields(raw)
	if err != nil {
		return "", err
	}
	data, err := json.Marshal(fields)
	return string(data), err
}

func projectOverviewColor(key string) (name, tint string) {
	if !validProjectColor(key) || key == "" {
		return "Без цвета", ""
	}
	for _, theme := range baseThemes {
		if theme.key == key {
			return theme.title, key
		}
	}
	return key, key
}
