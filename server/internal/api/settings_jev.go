package api

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/PavluninVladimir/sema/server/internal/engine"
)

var jevModes = []string{"Выключено", "Тень", "Активный"}

func (s *Server) providerJev(add func(Component)) {
	p := s.eng.JevPolicy()
	defaultMode := jevModes[0]
	mode := defaultMode
	switch p.Mode {
	case engine.JevShadow:
		mode = jevModes[1]
	case engine.JevActive:
		mode = jevModes[2]
	}
	number := func(name, label string, n int64, hint string) Field {
		return Field{Type: "text", Name: name, Label: label, Value: strconv.FormatInt(n, 10), Hint: hint}
	}
	decimal := func(name, label string, n float64) Field {
		return Field{Type: "text", Name: name, Label: label, Value: strconv.FormatFloat(n, 'f', -1, 64)}
	}
	add(Component{Type: "form", ID: "jev-mail-policy", Title: "Проверка спама через Jev", Style: formRows, Fields: []Field{
		{Type: "picker", Name: "mode", Label: "Режим", Options: jevModes, Value: mode, key: engine.JevPolicyKey, Default: &defaultMode,
			Hint: "Начните с тени. В ней письма размечает «Фильтр писем». Активный режим станет доступен после пройденного сравнения."},
		{Type: "text", Name: "model", Label: "Модель TypeSafe", Value: p.Model},
		number("timeout", "Тайм-аут, мс", int64(p.TimeoutMS), "От 50 до 5000 мс"),
		number("parallel", "Вызовов одновременно", int64(p.Parallel), "От 1 до 16"),
		number("confidence", "Минимальная уверенность, %", int64(p.ConfidencePercent), ""),
		number("daily", "Бюджет на день, микро-USD", p.DailyMicros, "1000 микро-USD равно $0,001"),
		number("attempt", "Максимум на попытку, микро-USD", p.AttemptMicros, "Задайте верхнюю оценку по своему тарифу. Этот резерв учитывается и при тайм-ауте."),
		decimal("input", "Цена миллиона входных токенов, USD", p.InputUSDPerMillion),
		decimal("output", "Цена миллиона выходных токенов, USD", p.OutputUSDPerMillion),
		decimal("false_spam", "Допустимая доля обычных писем в спаме, %", p.MaxFalseSpamPercent),
		decimal("missed", "Допустимая доля пропущенного спама, %", p.MaxMissedSpamPercent),
		number("p95", "Допустимая полная задержка p95, мс", p.MaxP95MS, ""),
		{Type: "toggle", Name: "agreed", Label: "Пороги согласованы до прогона", Value: strconv.FormatBool(p.ThresholdsAgreed)},
	}, Submit: &Action{Action: "save_jev_policy", Label: "Сохранить", Style: "primary"}})
	add(Component{Type: "text", Style: "secondary",
		Text: "Для сравнения подготовьте отдельную русскоязычную выборку с ручными метками. Запустите semacheck jev-evaluate с JSON-файлом выборки."})
	if report, ok := s.eng.JevReport(); ok {
		status := "пороги не пройдены"
		if report.Passed {
			status = "пороги пройдены для настроек этого прогона"
		}
		add(Component{Type: "text", Text: fmt.Sprintf("Последний прогон · %s · писем %d · уверенных ответов %d · недоступных %d · ошибок фильтра %d",
			status, report.Samples, report.Confident, report.Unavailable, report.BaselineErrors)})
		add(Component{Type: "text", Text: jevMetricLine("Фильтр писем", report.Baseline)})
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

func (s *Server) saveJevPolicy(params map[string]string) error {
	p := engine.JevPolicy{Model: params["model"], ThresholdsAgreed: params["agreed"] == "true"}
	switch params["mode"] {
	case jevModes[0]:
		p.Mode = engine.JevOff
	case jevModes[1]:
		p.Mode = engine.JevShadow
	case jevModes[2]:
		p.Mode = engine.JevActive
	default:
		return fmt.Errorf("выберите режим Jev")
	}
	var timeout, parallel, confidence int64
	for _, f := range []struct {
		name  string
		value *int64
	}{
		{"timeout", &timeout}, {"parallel", &parallel}, {"confidence", &confidence},
		{"daily", &p.DailyMicros}, {"attempt", &p.AttemptMicros}, {"p95", &p.MaxP95MS},
	} {
		value, err := strconv.ParseInt(strings.TrimSpace(params[f.name]), 10, 64)
		if err != nil {
			return fmt.Errorf("проверьте целые числа в настройках Jev")
		}
		*f.value = value
	}
	p.TimeoutMS, p.Parallel, p.ConfidencePercent = int(timeout), int(parallel), int(confidence)
	for _, f := range []struct {
		name  string
		value *float64
	}{
		{"input", &p.InputUSDPerMillion}, {"output", &p.OutputUSDPerMillion},
		{"false_spam", &p.MaxFalseSpamPercent}, {"missed", &p.MaxMissedSpamPercent},
	} {
		value, err := strconv.ParseFloat(strings.ReplaceAll(strings.TrimSpace(params[f.name]), ",", "."), 64)
		if err != nil {
			return fmt.Errorf("проверьте цены и пороги качества Jev")
		}
		*f.value = value
	}
	return s.eng.SaveJevPolicy(p)
}
