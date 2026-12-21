package ews

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestAppointmentsCalendarView(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		n := calls.Add(1)
		if !strings.Contains(string(raw), `<t:DistinguishedFolderId Id="calendar"/>`) || !strings.Contains(string(raw), `<m:CalendarView `) {
			t.Errorf("wrong folder or view")
		}
		if n == 1 && !strings.Contains(string(raw), `StartDate="2026-12-20T20:00:00Z"`) {
			t.Errorf("expected UTC")
		}
		if n == 4 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		last := ` IncludesLastItemInRange="true"`
		if n == 1 {
			last = ` IncludesLastItemInRange="false"`
		}
		if n > 4 {
			t.Error("repeated request after login refusal")
		}
		fmt.Fprintf(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages" xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types"><s:Body><m:FindItemResponse><m:ResponseMessages><m:FindItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:RootFolder%s><t:Items>`, last)
		// Один экземпляр на границе повторяется в обеих половинах.
		fmt.Fprint(w, `<t:CalendarItem><t:ItemId Id="series"/><t:Subject>Обед</t:Subject><t:Start>2026-12-21T07:30:00Z</t:Start><t:End>2026-12-21T08:30:00Z</t:End></t:CalendarItem>`)
		if n == 3 {
			fmt.Fprint(w, `<t:CalendarItem><t:ItemId Id="series"/><t:Subject>Ужин</t:Subject><t:Start>2026-12-21T17:00:00Z</t:Start><t:End>2026-12-21T17:30:00Z</t:End></t:CalendarItem>`)
		}
		fmt.Fprint(w, `</t:Items></m:RootFolder></m:FindItemResponseMessage></m:ResponseMessages></m:FindItemResponse></s:Body></s:Envelope>`)
	}))
	defer server.Close()
	c, err := NewClient(Config{URL: server.URL + "/EWS/Exchange.asmx", Auth: AuthBasic, Login: "office@example.org", Password: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 21, 0, 0, 0, 0, time.FixedZone("local", 14400))
	ctx := context.Background()
	if _, err := c.Appointments(ctx, start, start); err == nil || calls.Load() != 0 {
		t.Fatal("empty range sent")
	}
	end := start.AddDate(0, 0, 1)
	v, err := c.Appointments(ctx, start, end)
	if err != nil || len(v) != 2 || calls.Load() != 3 || v[1].Subject != "Ужин" {
		t.Fatal(v, err, calls.Load())
	}
	for i := 0; i < 2; i++ {
		if _, err = c.Appointments(ctx, start, end); !errors.Is(err, ErrLoginRefused) {
			t.Fatal("bad login response", err)
		}
	}
	if calls.Load() != 4 {
		t.Fatal("login retried")
	}
}

func TestAppointmentsIncompleteOrCancelled(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<Envelope><Body><FindItemResponse><ResponseMessages><FindItemResponseMessage ResponseClass="Success"><ResponseCode>NoError</ResponseCode><RootFolder><Items/></RootFolder></FindItemResponseMessage></ResponseMessages></FindItemResponse></Body></Envelope>`)
	}))
	defer server.Close()
	c, err := NewClient(Config{URL: server.URL + "/EWS/Exchange.asmx", Auth: AuthBasic, Login: "office@example.org", Password: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	from := time.Now()
	ctx, cancel := context.WithCancel(context.Background())
	if _, err = c.Appointments(ctx, from, from.Add(time.Hour)); err == nil {
		t.Fatal("missing completion flag")
	}
	cancel()
	if _, err = c.Appointments(ctx, from, from.Add(time.Hour)); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
