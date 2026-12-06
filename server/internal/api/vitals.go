package api

// Скорость экрана с живых заходов (ux-audit-fixes 9.6): ручка, куда клиент
// шлёт замеры, и раздел «Скорость экрана» на «Здоровье».

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

const vitalsPath = "/api/vitals"

const (
	vitalsMaxBody  = 16 << 10 // пачка — десятки замеров, не больше
	vitalsMaxItems = 40
	// vitalsPerHour — предел притока: замеры не должны раздувать базу,
	// даже если вкладку оставили открытой на неделю
	vitalsPerHour = 3000
)

// vitalNames — показатели и их подписи; границы — у web.dev для LCP, INP,
// CLS и своя для «касание → экран» (до 400 мс человек не замечает ожидания,
// больше секунды — замечает всегда).
var vitalNames = []struct {
	key, title string
	good, poor float64
	unit       string
	max        float64
}{
	{"tap", "Касание → экран", 400, 1000, "мс", 120000},
	{"lcp", "Первый экран (LCP)", 2500, 4000, "мс", 120000},
	{"inp", "Отклик на нажатие (INP)", 200, 500, "мс", 120000},
	{"cls", "Сдвиг раскладки (CLS)", 0.1, 0.25, "", 10},
}

// vitalScreen — группа экрана для замера: имя до «:», а у настроек и
// памяти — ещё раздел. Ни сущность (ящик, сервер, собеседник), ни номер
// письма или чата в базу не идут: скорости это не нужно, а адрес
// человека — личное.
func vitalScreen(addr string) string {
	if i := strings.IndexAny(addr, "@~^?#&"); i >= 0 {
		addr = addr[:i]
	}
	parts := strings.Split(addr, ":")
	keep := 1
	if (parts[0] == "settings" || parts[0] == "memory") && len(parts) > 1 {
		keep = 2
	}
	if len(parts) > keep {
		parts = parts[:keep]
	}
	for _, p := range parts {
		if p == "" || len(p) > 24 {
			return ""
		}
		for _, r := range p {
			if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' || r == '-') {
				return ""
			}
		}
	}
	return strings.Join(parts, ":")
}

// handleVitals — пачка замеров от клиента. Тело — JSON строкой (sendBeacon
// шлёт её как text/plain), запрос с чужого сайта не принимается.
func (s *Server) handleVitals(w http.ResponseWriter, r *http.Request) {
	if crossSite(r) {
		http.Error(w, "замеры с чужого сайта не принимаются", http.StatusForbidden)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, vitalsMaxBody+1))
	if err != nil || len(body) > vitalsMaxBody {
		http.Error(w, "пачка замеров слишком большая", http.StatusRequestEntityTooLarge)
		return
	}
	var in struct {
		Device string `json:"device"`
		Items  []struct {
			Screen string  `json:"screen"`
			Metric string  `json:"metric"`
			Value  float64 `json:"value"`
		} `json:"items"`
	}
	if err := json.Unmarshal(body, &in); err != nil {
		http.Error(w, "не разобрал замеры: "+err.Error(), http.StatusBadRequest)
		return
	}
	if in.Device != "phone" && in.Device != "desk" {
		http.Error(w, "устройство — phone или desk", http.StatusBadRequest)
		return
	}
	st := s.eng.Store()
	if st.CountVitalsSince(time.Now().Add(-time.Hour)) >= vitalsPerHour {
		w.WriteHeader(http.StatusNoContent) // лишнее молча не пишем: клиенту нечего с этим делать
		return
	}
	var items []store.VitalSample
	for _, it := range in.Items {
		if len(items) == vitalsMaxItems {
			break
		}
		sc := vitalScreen(it.Screen)
		if sc == "" || math.IsNaN(it.Value) || math.IsInf(it.Value, 0) || it.Value < 0 {
			continue
		}
		ok := false
		for _, v := range vitalNames {
			if v.key == it.Metric && it.Value <= v.max {
				ok = true
			}
		}
		if ok {
			items = append(items, store.VitalSample{Screen: sc, Device: in.Device, Metric: it.Metric, Value: it.Value})
		}
	}
	if err := st.AddVitals(time.Now(), items); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// vitalValue — значение показателя словами.
func vitalValue(unit string, v float64) string {
	if unit == "" {
		return fmt.Sprintf("%.2f", v)
	}
	if v >= 1000 {
		return fmt.Sprintf("%.1f с", v/1000)
	}
	return fmt.Sprintf("%.0f %s", v, unit)
}

// vitalsSection — раздел «Скорость экрана» на «Здоровье»: медиана и p75 по
// показателям, телефон и компьютер отдельно, за неделю.
func (s *Server) vitalsSection() Component {
	sec := Component{Type: "section", ID: "health-vitals", Title: "Скорость экрана · неделя"}
	since := time.Now().AddDate(0, 0, -7)
	stats, err := s.eng.Store().VitalStats(since)
	if err != nil || len(stats) == 0 {
		sec.Children = []Component{emptyState("Замеров пока нет",
			"Браузер меряет, как быстро открываются экраны у вас самих — на телефоне и на компьютере, — и присылает числа сюда. Без адресов и содержимого: только имя раздела и время.", "waveform.path.ecg")}
		return sec
	}
	devices := map[string]string{"phone": "Телефон", "desk": "Компьютер"}
	for _, v := range vitalNames {
		row := Component{Type: "row", ID: "vital-" + v.key, Subtitle: v.title}
		worst := ""
		for _, st := range stats {
			if st.Metric != v.key {
				continue
			}
			row.Facts = append(row.Facts, Prop{Label: devices[st.Device],
				Value: fmt.Sprintf("медиана %s · p75 %s · %s", vitalValue(v.unit, st.Median), vitalValue(v.unit, st.P75),
					fmt.Sprintf("%d %s", st.N, plural2(st.N, "замер", "замера", "замеров")))})
			lvl := LevelOK
			switch {
			case st.P75 > v.poor:
				lvl = LevelAlert
			case st.P75 > v.good:
				lvl = LevelWarn
			}
			if levelRank(lvl) > levelRank(worst) {
				worst = lvl
			}
		}
		if len(row.Facts) == 0 {
			continue
		}
		row.Level = worst
		sec.Children = append(sec.Children, row)
	}
	if slow, err := s.eng.Store().SlowestScreens(since, 3); err == nil && len(slow) > 0 {
		row := Component{Type: "row", ID: "vital-slow-screens", Subtitle: "Дольше всего открываются"}
		for _, sc := range slow {
			row.Facts = append(row.Facts, Prop{Label: sc.Screen + " · " + strings.ToLower(devices[sc.Device]),
				Value: "p75 " + vitalValue("мс", sc.P75)})
		}
		sec.Children = append(sec.Children, row)
	}
	return sec
}

// levelRank — тяжесть уровня для выбора худшего.
func levelRank(l string) int {
	switch l {
	case LevelAlert:
		return 3
	case LevelWarn:
		return 2
	case LevelOK:
		return 1
	}
	return 0
}
