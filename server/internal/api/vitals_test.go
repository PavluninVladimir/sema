package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Старый клиент по-прежнему может доставить пакет. Проверяем, что адреса
// и недопустимые метрики не попадают в журнал.
func TestVitalsEndpoint(t *testing.T) {
	s, st := testServer(t)
	h := s.Handler()
	post := func(body string, hdr map[string]string) int {
		r := httptest.NewRequest("POST", vitalsPath, strings.NewReader(body))
		r.RemoteAddr, r.Host = "127.0.0.1:5000", "127.0.0.1"
		r.Header.Set("Content-Type", "text/plain;charset=UTF-8")
		for k, v := range hdr {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	items := `[` +
		`{"screen":"inbox@me@mail.example","metric":"tap","value":320},` +
		`{"screen":"inbox","metric":"tap","value":900},` +
		`{"screen":"inbox","metric":"tap","value":450},` +
		`{"screen":"chat:42","metric":"inp","value":180},` +
		`{"screen":"settings:servers@srv~rules","metric":"cls","value":0.04},` +
		`{"screen":"inbox","metric":"lcp","value":-5},` +
		`{"screen":"inbox","metric":"evil","value":5},` +
		`{"screen":"<script>","metric":"tap","value":5}]`
	if code := post(`{"device":"phone","items":`+items+`}`, nil); code != http.StatusNoContent {
		t.Fatalf("пачка: код %d", code)
	}
	if code := post(`{"device":"phone","items":[{"screen":"inbox","metric":"tap","value":1}]}`, map[string]string{"Sec-Fetch-Site": "cross-site"}); code != http.StatusForbidden {
		t.Errorf("с чужого сайта: код %d, ждали 403", code)
	}
	if code := post(`{"device":"tv","items":[]}`, nil); code != http.StatusBadRequest {
		t.Errorf("неизвестное устройство: код %d", code)
	}
	stats, err := st.VitalStats(time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, v := range stats {
		n += v.N
		if v.Metric == "tap" && (v.N != 3 || v.Median != 450 || v.P75 != 900) {
			t.Errorf("касание → экран: %+v", v)
		}
	}
	if n != 5 {
		t.Errorf("записано %d замеров, ждали 5 (чужое и отрицательное — мимо)", n)
	}
	screens, _ := st.SlowestScreens(time.Now().Add(-time.Hour), 5)
	for _, sc := range screens {
		if strings.Contains(sc.Screen, "@") || strings.Contains(sc.Screen, "mail") {
			t.Errorf("в базе адрес ящика: %q", sc.Screen)
		}
	}
	for addr, want := range map[string]string{"inbox@me@mail.example": "inbox", "chat:42": "chat",
		"settings:servers@srv~rules": "settings:servers", "memory:node:5": "memory:node", "msg:7": "msg", "<b>": ""} {
		if got := vitalScreen(addr); got != want {
			t.Errorf("vitalScreen(%q) = %q, ждали %q", addr, got, want)
		}
	}
}
