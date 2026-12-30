package api

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPersonalChannelScreen(t *testing.T) {
	s, _ := testServer(t)
	doc, err := s.buildScreen("settings:agents~sync", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(doc)
	if doc.Heading != "Синхронизация пространства" || !strings.Contains(string(b), "Личные задачи") || !strings.Contains(string(b), "Обмен выключен") {
		t.Fatalf("нет состава личного пространства: %s", b)
	}
	if _, err = s.execute(actionRequest{Action: "personal_sync_on", Target: "unknown"}); err == nil {
		t.Fatal("неизвестное устройство принято")
	}
}
