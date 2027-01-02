package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
)

func (s *Server) profileDeskNotifyCount(ctx context.Context, peer string) (int, error) {
	request := profileHTTPRequest{Method: http.MethodGet, URI: "/api/ui?screen=notifications"}
	raw, err := packProfileHTTP(request, nil)
	if err != nil {
		return 0, err
	}
	raw, err = s.eng.RequestProfileHTTP(ctx, peer, raw)
	if err != nil {
		return 0, err
	}
	var reply profileHTTPResponse
	body, err := unpackProfileHTTP(raw, &reply)
	if err != nil || reply.Status != http.StatusOK {
		return 0, errors.New("экран уведомлений профиля недоступен")
	}
	return readProfileDeskNotifyCount(body)
}

func readProfileDeskNotifyCount(body []byte) (int, error) {
	var doc struct {
		Screen                string
		DeskNotificationCount *int
		Tabs                  []Filter
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return 0, err
	}
	if doc.Screen == notifyScreen {
		if doc.DeskNotificationCount != nil && *doc.DeskNotificationCount >= 0 {
			return *doc.DeskNotificationCount, nil
		}
		// В прежней Сёме число находится только на вкладке запроса.
		for _, tab := range doc.Tabs {
			if tab.ID != notifyScreen {
				continue
			}
			if tab.Title == "Запросы" {
				return 0, nil
			}
			if count, ok := strings.CutPrefix(tab.Title, "Запросы · "); ok {
				if n, err := strconv.Atoi(count); err == nil && n >= 0 {
					return n, nil
				}
			}
		}
	}
	return 0, errors.New("счётчик запросов профиля недоступен")
}
