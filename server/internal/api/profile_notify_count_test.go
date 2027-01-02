package api

import "testing"

func TestReadProfileDeskNotifyCountSupportsOldAndCurrentBackend(t *testing.T) {
	for _, tc := range []struct {
		body string
		want int
	}{
		{`{"screen":"notifications","deskNotificationCount":0,"tabs":[{"id":"notifications","title":"Запросы · 8"}]}`, 0},
		{`{"screen":"notifications","deskNotificationCount":3}`, 3},
		{`{"screen":"notifications","tabs":[{"id":"notifications","title":"Запросы · 3"}]}`, 3},
		{`{"screen":"notifications","tabs":[{"id":"notifications","title":"Запросы"}]}`, 0},
	} {
		got, err := readProfileDeskNotifyCount([]byte(tc.body))
		if err != nil || got != tc.want {
			t.Fatalf("%s: %d, %v; want %d", tc.body, got, err, tc.want)
		}
	}
	if _, err := readProfileDeskNotifyCount([]byte(`{"screen":"inbox","deskNotificationCount":10}`)); err == nil {
		t.Fatal("неверный экран принят за счётчик уведомлений")
	}
}
