package api

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/PavluninVladimir/sema/server/internal/engine"
)

var jevModes = []string{"Выключено", "Теневой режим", "Активный режим"}

func (s *Server) buildMailClassifier(doc *Document) {
	doc.Heading, doc.Layout = mailClassifierTitle, "read"
	add := func(c Component) { doc.Components = append(doc.Components, c) }
	add(Component{Type: "crumb", Actions: []Action{{Action: "$goto", Target: modelsScreen, Label: "‹ Роли"}}})

	models, label := s.modelLabels(s.eng.ModelCards())
	role := s.eng.Role(engine.RoleFilter)
	baseline := role.Model
	if baseline == "" {
		baseline = s.eng.ActiveProvider()
	}
	if !slices.Contains(models, label(baseline)) {
		models = append([]string{label(baseline)}, models...)
	}
	add(Component{Type: "form", ID: "mail-classifier-model", Title: "Модель с промптом", Style: formRows,
		Caption: "Размечает письма без Jev, в теневом режиме и когда Jev не может принять решение.",
		Fields:  []Field{{Type: "picker", Name: "value", Label: "Модель", Value: label(baseline), Options: models}},
		Submit:  &Action{Action: "set_role_model", Target: role.Name, Label: "Сохранить", Style: "primary"}})
	add(Component{Type: "row", Layout: "wide", ID: "mail-classifier-skill", Subtitle: "Скилл «Классификация спама»",
		Actions: []Action{{Action: "$goto", Target: engine.SkillScreen(engine.MailSpamSkill), Label: "Открыть скилл", Style: "plain"}}})

	s.mailClassifierJev(add)
}

func (s *Server) mailClassifierJev(add func(Component)) {
	p := s.eng.JevPolicy()
	_, keySet := s.eng.ProviderKeySet(engine.TypeSafeProvider)
	defaultMode := jevModes[0]
	mode := defaultMode
	switch p.Mode {
	case engine.JevShadow:
		mode = jevModes[1]
	case engine.JevActive:
		mode = jevModes[2]
	}
	const modelGroup = "Ограничения и тарифы"
	const thresholdsGroup = "Пороги для сравнения"
	number := func(group, name, label string, n int64, hint string) Field {
		return Field{Type: "text", Name: name, Label: label, Value: strconv.FormatInt(n, 10), Hint: hint, Group: group}
	}
	decimal := func(group, name, label string, n float64) Field {
		return Field{Type: "text", Name: name, Label: label, Value: strconv.FormatFloat(n, 'f', -1, 64), Group: group}
	}
	models, catalogNote := s.decisionModels(p)
	form := Component{Type: "form", ID: "jev-mail-policy", Title: "Настройки Jev", Style: formRows,
		Caption: "Теневой режим сравнивает решения на письмах с разрешённой передачей. Для запуска укажите дневной бюджет и лимит на попытку.",
		Fields: []Field{
			{Type: "picker", Name: "model", Label: "Модель Jev", Value: p.Model, Options: models},
			{Type: "picker", Name: "mode", Label: "Режим Jev", Options: jevModes, Value: mode, key: engine.JevPolicyKey, Default: &defaultMode,
				Hint: "Активный режим станет доступен после пройденного сравнения."},
			{Type: "text", Name: "daily_usd", Label: "Дневной бюджет, USD", Value: formatJevUSD(p.DailyMicros),
				Hint: "Должен покрывать хотя бы одну попытку."},
			{Type: "text", Name: "attempt_usd", Label: "Лимит на попытку, USD", Value: formatJevUSD(p.AttemptMicros),
				Hint: "Верхняя стоимость запроса по вашему тарифу. Лимит резервируется и при тайм-ауте."},
			number(modelGroup, "timeout", "Тайм-аут, мс", int64(p.TimeoutMS), "От 50 до 5000 мс"),
			number(modelGroup, "parallel", "Вызовов одновременно", int64(p.Parallel), "От 1 до 16"),
			number(modelGroup, "confidence", "Минимальная уверенность, %", int64(p.ConfidencePercent), ""),
			decimal(modelGroup, "input", "Цена миллиона входных токенов, USD", p.InputUSDPerMillion),
			decimal(modelGroup, "output", "Цена миллиона выходных токенов, USD", p.OutputUSDPerMillion),
			decimal(thresholdsGroup, "false_spam", "Допустимая доля обычных писем в спаме, %", p.MaxFalseSpamPercent),
			decimal(thresholdsGroup, "missed", "Допустимая доля пропущенного спама, %", p.MaxMissedSpamPercent),
			number(thresholdsGroup, "p95", "Допустимая полная задержка p95, мс", p.MaxP95MS, "95 из 100 проверок должны уложиться в этот срок."),
			{Type: "toggle", Group: thresholdsGroup, Name: "agreed", Label: "Пороги согласованы до прогона", Value: strconv.FormatBool(p.ThresholdsAgreed)},
		}, Submit: &Action{Action: "save_jev_policy", Label: "Сохранить", Style: "primary"}}

	if p.Connection != "" {
		form.Title = "Настройки принятия решений"
		form.Fields = form.Fields[1:]
		form.Fields[0].Label = "Режим проверки писем"
		add(Component{Type: "row", Layout: "wide", ID: "mail-classifier-jev", Subtitle: "Принятие решений", Caption: p.Connection, Actions: []Action{{Action: "$goto", Target: modelsScreen, Label: "Выбрать модель"}}})
		add(form)
	} else if !keySet {
		add(Component{Type: "row", Layout: "wide", ID: "mail-classifier-jev", Subtitle: "TypeSafe Jev",
			Caption: "Можно подключить для теневой проверки и сравнения моделей.",
			Actions: []Action{{Action: "$goto", Target: providerAddr(engine.TypeSafeProvider, providerTabKey), Label: "Подключить TypeSafe", Style: "plain"}}})
		form.Title = ""
		add(Component{Type: "section", ID: "mail-classifier-jev-setup", Title: "Настройки Jev", Collapsed: true, Children: []Component{form}})
		return
	} else {
		add(Component{Type: "row", Layout: "wide", ID: "mail-classifier-jev", Subtitle: "TypeSafe Jev",
			Caption: catalogNote, Actions: []Action{{Action: "refresh_jev_catalog", Label: "Обновить модели"}}})
		add(form)
	}

	add(Component{Type: "text", Style: "secondary",
		Text: "Для сравнения подготовьте отдельную русскоязычную выборку с ручными метками. Запустите semacheck jev-evaluate с JSON-файлом выборки."})
	if report, ok := s.eng.JevReport(); ok {
		status := "пороги не пройдены"
		if report.Passed {
			status = "пороги пройдены для настроек этого прогона"
		}
		add(Component{Type: "text", Text: fmt.Sprintf("Последний прогон · %s · писем %d · уверенных ответов %d · недоступных %d · ошибок фильтра %d",
			status, report.Samples, report.Confident, report.Unavailable, report.BaselineErrors)})
		add(Component{Type: "text", Text: jevMetricLine("Модель с промптом", report.Baseline)})
		if report.Jev != nil {
			add(Component{Type: "text", Text: jevMetricLine("Ответы Jev", *report.Jev)})
		}
		add(Component{Type: "text", Text: jevMetricLine("Jev с резервным фильтром", report.WithJev)})
	}
}

func jevMetricLine(label string, metrics engine.JevMetrics) string {
	price := "стоимость неизвестна"
	if metrics.USDPer1000 != nil {
		price = fmt.Sprintf("$%.4f за 1000 писем (оценка)", *metrics.USDPer1000)
	}
	return fmt.Sprintf("%s · обычные в спаме %.2f%% · пропущенный спам %.2f%% · p95 %d мс · %s",
		label, metrics.FalseSpamPercent, metrics.MissedSpamPercent, metrics.P95MS, price)
}

func formatJevUSD(micros int64) string {
	const perUSD = 1_000_000
	whole, fraction := micros/perUSD, micros%perUSD
	if fraction == 0 {
		return strconv.FormatInt(whole, 10)
	}
	return strings.TrimRight(fmt.Sprintf("%d.%06d", whole, fraction), "0")
}

func parseJevUSD(raw string) (int64, error) {
	raw = strings.ReplaceAll(strings.TrimSpace(raw), ",", ".")
	whole, fraction, _ := strings.Cut(raw, ".")
	if (whole == "" && fraction == "") || len(fraction) > 6 || strings.ContainsAny(raw, "+-") {
		return 0, fmt.Errorf("укажите сумму в USD, до шести знаков после запятой")
	}
	value, err := strconv.ParseInt(whole+fraction+strings.Repeat("0", 6-len(fraction)), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("укажите сумму в USD, до шести знаков после запятой")
	}
	return value, nil
}

func (s *Server) saveJevPolicy(params map[string]string) error {
	p := engine.JevPolicy{Model: params["model"], ThresholdsAgreed: params["agreed"] == "true"}
	if old := s.eng.JevPolicy(); old.Connection != "" {
		p.Connection, p.Route, p.Model = old.Connection, old.Route, old.Model
	}
	invalid := formFieldErrors{}
	switch params["mode"] {
	case jevModes[0]:
		p.Mode = engine.JevOff
	case jevModes[1], "Тень":
		p.Mode = engine.JevShadow
	case jevModes[2], "Активный":
		p.Mode = engine.JevActive
	default:
		invalid["mode"] = "выберите режим Jev"
	}

	var timeout, parallel, confidence int64
	for _, f := range []struct {
		name  string
		value *int64
	}{
		{"timeout", &timeout}, {"parallel", &parallel}, {"confidence", &confidence}, {"p95", &p.MaxP95MS},
	} {
		value, err := strconv.ParseInt(strings.TrimSpace(params[f.name]), 10, 64)
		if err != nil {
			invalid[f.name] = "укажите целое число"
			continue
		}
		*f.value = value
	}
	p.TimeoutMS, p.Parallel, p.ConfidencePercent = int(timeout), int(parallel), int(confidence)

	budgetNames := map[string]string{}
	for _, f := range []struct {
		name  string
		value *int64
	}{{"daily", &p.DailyMicros}, {"attempt", &p.AttemptMicros}} {
		inUSD := f.name + "_usd"
		if raw, ok := params[inUSD]; ok {
			budgetNames[f.name] = inUSD
			value, err := parseJevUSD(raw)
			if err != nil {
				invalid[inUSD] = err.Error()
				continue
			}
			*f.value = value
			continue
		}
		// Вызовы прежнего API по-прежнему передают целые микро-USD.
		value, err := strconv.ParseInt(strings.TrimSpace(params[f.name]), 10, 64)
		if err != nil {
			invalid[f.name] = "укажите целое число микро-USD"
			continue
		}
		*f.value = value
	}
	for _, f := range []struct {
		name  string
		value *float64
	}{
		{"input", &p.InputUSDPerMillion}, {"output", &p.OutputUSDPerMillion},
		{"false_spam", &p.MaxFalseSpamPercent}, {"missed", &p.MaxMissedSpamPercent},
	} {
		value, err := strconv.ParseFloat(strings.ReplaceAll(strings.TrimSpace(params[f.name]), ",", "."), 64)
		if err != nil {
			invalid[f.name] = "укажите число"
			continue
		}
		*f.value = value
	}
	if len(invalid) > 0 {
		return invalid
	}
	err := s.eng.SaveJevPolicy(p)
	var invalidPolicy engine.JevPolicyErrors
	if !errors.As(err, &invalidPolicy) {
		return err
	}
	for name, message := range invalidPolicy {
		if mapped := budgetNames[name]; mapped != "" {
			name = mapped
		}
		invalid[name] = message
	}
	return invalid
}

func (s *Server) decisionModels(p engine.JevPolicy) ([]string, string) {
	models := []string{"jev-latest", "jev-1.14.0", "jev-1.13.0"}
	catalogNote := "Доступны начальные варианты. Обновите список, чтобы получить текущие модели TypeSafe."
	if catalog, ok := s.eng.ProviderCatalog(engine.TypeSafeProvider); ok {
		models = append(models, catalog.Names...)
		catalogNote = "Список обновлён " + whenText(catalog.When)
	}
	models = append(models, p.Model)
	slices.Sort(models)
	models = slices.Compact(models)

	return models, catalogNote
}

func (s *Server) decisionAssignment(text []string, label func(string) string) Component {
	p := s.eng.JevPolicy()
	models, _ := s.decisionModels(p)
	for i := range models {
		models[i] += " · TypeSafe"
	}
	models = append(models, text...)
	value := p.Model + " · TypeSafe"
	if p.Connection != "" {
		value = label(p.Connection)
	}
	status := "Проверка почты выключена"
	switch p.Mode {
	case engine.JevShadow:
		status = "Теневой режим"
	case engine.JevActive:
		status = "Активный режим"
	}
	if s.eng.LearnJevOn() {
		status += " · Оценка навыков"
	}
	actions := []Action{{Action: "$goto", Target: mailClassifierScreen, Label: "Режим и лимиты"}}
	if p.Connection != "" {
		if !s.eng.DecisionReady(p) {
			status = "Модель недоступна"
		}
	} else if _, ok := s.eng.ProviderKeySet(engine.TypeSafeProvider); ok {
		actions = append(actions, Action{Action: "refresh_jev_catalog", Label: "Обновить модели"})
	} else {
		status = "Нет ключа TypeSafe"
		actions = append(actions, Action{Action: "$goto", Target: providerAddr(engine.TypeSafeProvider, providerTabKey), Label: "Подключить TypeSafe"})
	}
	return Component{Type: "row", ID: "decision-model", Subtitle: "Принятие решений", Layout: "wide",
		Cells:    []Cell{{Select: &Select{Name: "value", Options: models, Value: value, Action: Action{Action: "set_decision_model"}}}, {Text: "—"}, {Text: fmt.Sprintf("%d мс", p.TimeoutMS)}, {Text: "—"}},
		Children: []Component{{Type: "row", Subtitle: status, Caption: "Модель для классификации писем и оценки черновиков навыков. Для каждого сценария действует своё разрешение.", Actions: actions}}}
}
func (s *Server) selectDecisionModel(value string) error {
	p := s.eng.JevPolicy()
	if !strings.HasSuffix(value, " · TypeSafe") {
		cards := s.eng.ModelCards()
		for _, c := range cards {
			if !c.Gone && c.Name == modelName(value) {
				return s.eng.SetDecisionConnection(c.Name)
			}
		}
		return errors.New("обновите список доступных моделей")
	}
	options, _ := s.decisionModels(p)
	name := strings.TrimSuffix(value, " · TypeSafe")
	if !slices.Contains(options, name) {
		return errors.New("обновите список моделей Jev")
	}
	if p.Mode == engine.JevActive && (name != p.Model || p.Connection != "") {
		return errors.New("Сначала переведите Jev в теневой режим и проверьте новую модель.")
	}
	p.Connection, p.Route = "", ""
	p.Model = name
	return s.eng.SaveJevPolicy(p)
}
