package store

import "strings"

const (
	AgentDeviceRole   = "житель" // Хранимое и протокольное значение.
	AgentGatewayRole  = "шлюз"
	AgentDeviceTitle  = "Устройство"
	AgentGatewayTitle = "Шлюз"
)

func AgentRoleTitle(role string) string {
	switch role {
	case "", AgentDeviceRole, AgentDeviceTitle:
		return AgentDeviceTitle
	case AgentGatewayRole, AgentGatewayTitle:
		return AgentGatewayTitle
	default:
		return "Неизвестная роль"
	}
}

// AgentRoleText переводит прежние подписи ролей в системных заметках и журнале.
var agentRolesInText = strings.NewReplacer(
	"«"+AgentDeviceRole+"»", "«"+AgentDeviceTitle+"»",
	"«"+AgentGatewayRole+"»", "«"+AgentGatewayTitle+"»",
)

func AgentRoleText(text string) string { return agentRolesInText.Replace(text) }

var macProductNames = strings.NewReplacer(
	"Sema Desk", "Сёма на Mac",
	"Сёма Desk", "Сёма на Mac",
	"Сёма Деск", "Сёма на Mac",
)

func MacDisplayName(text string) string {
	if text == "Desk" {
		return "Сёма на Mac"
	}
	return macProductNames.Replace(text)
}
