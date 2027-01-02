package api

import (
	"fmt"
	"strings"

	"github.com/PavluninVladimir/sema/server/internal/auth"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

// На экран и в поисковый индекс попадают только варианты политик. Состав
// пар, адреса календарей и идентификаторы разрешений остаются у Desk.
func (s *Server) agendaControls() []Component {
	a, rev, err := s.eng.Store().AgendaSettings()
	if err != nil {
		return []Component{{Type: "row", Title: "Настройки повестки недоступны", Level: "warn"}}
	}
	mode := s.settingField(store.ProfileMode.Key, "mode", "Обработка данных профиля", "В локальном и гибридном режимах модели и эмбеддеры доступны только на устройстве. Гибридный разрешает отдельные поручения календаря.", "")
	mode.Type, mode.Value = "picker", a.Mode
	mode.Options = []string{store.ProfileNormal, store.ProfileLocal, store.ProfileHybrid}
	mode.OptionLabels = []string{"Обычная", "На устройстве", "Гибридная"}
	share := s.settingField("agenda.preferences", "visibility", "Общая повестка на Mac", "Сроки задач и направления резервирования выбираются отдельно в приложении на Mac.", "")
	share.Type, share.Value = "picker", a.Visibility
	share.Options = []string{"hidden", "busy", "details"}
	share.OptionLabels = []string{"Скрыть события", "Только занятость", "С названиями"}
	hidden := "hidden"
	share.Default = &hidden
	return []Component{
		{Type: "form", ID: "agenda-profile", Style: formRows, Title: "Приватность и календарь", Fields: []Field{mode, share}, Submit: &Action{Action: "set_agenda_profile", Target: rev, Label: "Сохранить"}},
		{Type: "form", ID: "agenda-timing", Style: formRows, Title: "Резервирование времени", Fields: []Field{
			s.settingField(agendaRetrySeconds.Key, "retry", "Проверять очередь", "Повтор незавершённых резервов.", "с"),
			s.settingField(agendaPollSeconds.Key, "poll", "Сверять календари", "Проверка изменений в подключённых календарях.", "с"),
		}, Submit: &Action{Action: "set_agenda_timing", Label: "Сохранить"}},
	}
}

func (s *Server) saveAgendaProfile(req actionRequest) error {
	if auth.DeskOn() && !req.desk {
		return fmt.Errorf("приватность этого профиля настраивается только в приложении на Mac")
	}
	st := s.eng.Store()
	a, rev, err := st.AgendaSettings()
	if err != nil {
		return err
	}
	if req.Target != rev {
		return fmt.Errorf("параметры изменились, откройте настройки заново")
	}
	if mode, ok := req.Params["mode"]; ok {
		a.Mode = mode
	}
	if visibility, ok := req.Params["visibility"]; ok {
		a.Visibility = visibility
	}
	if !a.Valid() {
		return fmt.Errorf("проверьте режим и снимите несовместимые направления резервирования в приложении на Mac")
	}
	for _, r := range a.Routes {
		if strings.HasPrefix(r.To, "remote:") && a.Mode != store.ProfileHybrid {
			return fmt.Errorf("сначала отключите удалённые резервы в приложении на Mac")
		}
	}
	return st.SaveAgendaSettings(a, rev)
}
