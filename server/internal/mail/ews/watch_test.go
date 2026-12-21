package ews

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestDeskStreamingEvents(t *testing.T) {
	var unsub atomic.Bool
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body := string(raw)
		switch {
		case strings.Contains(body, "<m:Subscribe>"):
			fmt.Fprint(w, "<Envelope><Body><SubscribeResponse><ResponseMessages><SubscribeResponseMessage ResponseClass=\"Success\"><ResponseCode>NoError</ResponseCode><SubscriptionId>a&amp;b</SubscriptionId></SubscribeResponseMessage></ResponseMessages></SubscribeResponse></Body></Envelope>")
		case strings.Contains(body, "<m:GetStreamingEvents>") && strings.Contains(body, "a&amp;b"):
			fmt.Fprint(w, "<Envelope><Body><ResponseCode>NoError</ResponseCode><Notifications><Notification><NewMailEvent/></Notification></Notifications></Body></Envelope>")
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		case strings.Contains(body, "<m:Unsubscribe>"):
			unsub.Store(true)
			fmt.Fprint(w, "<Envelope/>")
		default:
			w.WriteHeader(400)
		}
	}))
	defer server.Close()
	client, err := NewClient(Config{URL: server.URL + "/EWS/Exchange.asmx", Auth: "basic", Login: "a", Password: "b"})
	if err != nil {
		t.Fatal(err)
	}
	active, n := false, 0
	_ = client.WatchInbox(ctx, func() { active = true }, func() { n++; cancel() })
	if !active || n != 1 || !unsub.Load() || ctx.Err() != context.Canceled {
		t.Fatal("stream event did not arrive before HTTP close", active, n, unsub.Load(), ctx.Err())
	}
	if readChanges(strings.NewReader("<ResponseCode>ErrorInvalidSubscription</ResponseCode>"), func() { t.Fatal("false active") }, func() { t.Fatal("false event") }) == nil {
		t.Fatal("no fallback")
	}
}
