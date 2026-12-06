package api

// Приём старых замеров браузеров, которые открыли интерфейс до обновления.

import (
	"encoding/json"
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

// vitalNames ограничивает показатели и диапазоны старого протокола.
var vitalNames = []struct {
	key string
	max float64
}{
	{"tap", 120000},
	{"lcp", 120000},
	{"inp", 120000},
	{"cls", 10},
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
