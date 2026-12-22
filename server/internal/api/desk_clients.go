package api

import (
	"fmt"
	"github.com/PavluninVladimir/sema/server/internal/llm"
)

const deskClientsScreen = modelsScreen + "~clients"

var deskClients = map[string]string{"codex": "Codex", "claude": "Claude Code", "pi": "Pi"}

func (s *Server) deskClients(doc *Document) error {
	doc.Heading = "Клиенты ИИ"
	doc.Subheading = "Используется вход в программу на компьютере с сервером Сёмы. Для ответа запрос может уйти внешней модели."
	doc.Components = []Component{{Type: "crumb", Actions: []Action{{Action: "$goto", Target: modelsScreen + "~providers", Label: "‹ Провайдеры"}}}}
	providers := s.eng.Providers()
	cards := s.eng.ModelCards()
	group := Component{Type: "section", ID: "desk-clients", Title: "Подключение без ключа в Сёме"}
	for _, cmd := range []string{"codex", "pi", "claude"} {
		for _, p := range providers {
			if p.Kind != "cli" || p.BaseURL != cmd {
				continue
			}
			row := Component{Type: "row", Subtitle: deskClients[cmd], Caption: "Войдите в аккаунт в самой программе. После подключения выберите модель на вкладке «Роли»."}
			if _, err := llm.ClientPath(cmd); err != nil {
				row.Caption = fmt.Sprintf("Установите %s и выполните вход. Команда %s не найдена.", row.Subtitle, cmd)
				row.Badge = "Не найден"
			} else {
				row.Badge = "Установлен"
				row.Actions = []Action{{Action: "add_cli_model", Target: p.Name, Label: "Подключить", Style: "primary"}}
			}
			count := 0
			legacy := false
			for _, card := range cards {
				if card.Type != "cli" || card.BaseURL != cmd {
					continue
				}
				if cmd != "claude" && card.Model == cmd {
					legacy = true
					continue
				}
				if !card.Gone {
					count++
				}
			}
			if (count > 0 || legacy) && row.Badge != "Не найден" {
				row.Badge = "Подключён"
				row.Caption = plural(count, "модель", "модели", "моделей")
				row.Actions = []Action{{Action: "$goto", Target: providerAddr(p.Name, providerTabKey), Label: "Открыть"}}
				if cmd != "claude" {
					if count == 0 {
						row.Caption = "Обновите список, чтобы выбрать конкретную модель для каждой роли."
					}
					row.Actions = append(row.Actions, Action{Action: "add_cli_model", Target: p.Name, Label: "Обновить список моделей"})
				}
			}
			group.Children = append(group.Children, row)
			break
		}
	}
	doc.Components = append(doc.Components, group)
	return nil
}
