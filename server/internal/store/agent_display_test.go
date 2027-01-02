package store

import (
	"strings"
	"testing"
)

func TestAgentDisplayForStoredNotifications(t *testing.T) {
	st := testStore(t)
	for _, original := range []*Notification{
		{Key: "agent:machine", Source: "core", Title: "Сёма Деск", Summary: "роль «" + AgentDeviceRole + "»",
			Fields: []NotifyField{{Label: "Роль", Value: AgentDeviceRole}}},
		{Key: "agent-role:machine", Source: "core", Title: "Несовпадение ролей",
			Summary: "закреплена «" + AgentGatewayRole + "», назвался «" + AgentDeviceRole + "»",
			Fields:  []NotifyField{{Label: "Закреплена", Value: AgentGatewayRole}, {Label: "Назвался", Value: AgentDeviceRole}}},
	} {
		id, err := st.PutNotification(original)
		if err != nil {
			t.Fatal(err)
		}
		n, ok := st.Notification(id)
		if !ok || !strings.Contains(n.Summary, "«"+AgentDeviceTitle+"»") || strings.Contains(n.Summary, AgentDeviceRole) ||
			n.Fields[len(n.Fields)-1].Value != AgentDeviceTitle {
			t.Fatalf("unexpected display: %+v", n)
		}
		if original.Key == "agent:machine" && n.Title != "Сёма на Mac" {
			t.Errorf("unexpected Mac title: %q", n.Title)
		}
		var stored string
		if err := st.db.QueryRow("SELECT summary FROM notifications WHERE id=?", id).Scan(&stored); err != nil || stored != original.Summary {
			t.Fatalf("stored record changed: %q, %v", stored, err)
		}
	}
}
