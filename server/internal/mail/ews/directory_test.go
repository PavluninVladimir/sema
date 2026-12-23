package ews

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestDeskDirectoryAndAvailability(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		q := string(b)
		fmt.Fprint(w, "<Envelope><Body>")
		if strings.Contains(q, "ResolveNames") {
			if !strings.Contains(q, "Ив &amp; Ко") || !strings.Contains(q, "ActiveDirectoryContacts") {
				t.Error("name wasn't escaped")
			}
			fmt.Fprint(w, `<ResolveNamesResponse><ResponseMessages><ResolveNamesResponseMessage ResponseClass="Warning"><ResponseCode>ErrorNameResolutionMultipleResults</ResponseCode><ResolutionSet><Resolution><Mailbox><Name>Иванов</Name><EmailAddress>a@example.com</EmailAddress></Mailbox></Resolution><Resolution><Mailbox><Name>Иванова</Name><RoutingType>EX</RoutingType><EmailAddress>/o=corp/ou=abc</EmailAddress></Mailbox><Contact><EmailAddresses><Entry>SMTP:b@example.com</Entry><Entry>smtp:A@example.com</Entry></EmailAddresses></Contact></Resolution></ResolutionSet></ResolveNamesResponseMessage></ResponseMessages></ResolveNamesResponse>`)
		} else {
			if !strings.Contains(q, "2026-12-24T05:30:00") || !strings.Contains(q, "MergedOnly") || strings.Contains(q, "Detailed") {
				t.Error("time or privacy")
			}
			fmt.Fprint(w, `<GetUserAvailabilityResponse><FreeBusyResponseArray>`)
			for _, s := range []string{"0000", "0010", "0020", "0030", "0040", "00", "000x", "denied"} {
				cls := "Success"
				if s == "denied" {
					cls = "Error"
					s = "0000"
				}
				fmt.Fprintf(w, `<FreeBusyResponse><ResponseMessage ResponseClass="%s"><ResponseCode>NoError</ResponseCode></ResponseMessage><FreeBusyView><MergedFreeBusy>%s</MergedFreeBusy></FreeBusyView></FreeBusyResponse>`, cls, s)
			}
			fmt.Fprint(w, `</FreeBusyResponseArray></GetUserAvailabilityResponse>`)
		}
		fmt.Fprint(w, "</Body></Envelope>")
	}))
	defer srv.Close()
	c, err := NewClient(Config{URL: srv.URL + "/EWS/Exchange.asmx", Auth: AuthBasic, Login: "office@example.org", Password: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := c.ResolveNames(context.Background(), "Ив & Ко")
	if err != nil || len(p) != 2 || p[1].Email != "b@example.com" {
		t.Fatal(p, err)
	}
	from := time.Date(2026, 12, 24, 9, 30, 0, 0, time.FixedZone("local", 14400))
	var addresses []string
	for i := range 8 {
		addresses = append(addresses, fmt.Sprintf("person%d@example.com", i))
	}
	out, err := c.Availability(context.Background(), addresses, from, from.Add(time.Hour))
	if err != nil || strings.Join(out, ",") != "Свободен,Под вопросом,Занят,Вне офиса,Нет данных,Нет данных,Нет данных,Нет данных" {
		t.Fatal(out, err)
	}
	if _, err = c.Availability(context.Background(), []string{"x<z"}, from, from.Add(time.Hour)); err == nil {
		t.Error("bad address")
	}
}

func TestSenderDirectoryMatchesOnlyExactSMTP(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		fmt.Fprint(w, "<Envelope><Body>")
		if strings.Contains(string(raw), "<m:GetUserPhoto>") {
			if !strings.Contains(string(raw), "HR96x96") {
				t.Error("wrong photo size")
			}
			fmt.Fprint(w, `<GetUserPhotoResponseMessage ResponseClass="Success"><ResponseCode>NoError</ResponseCode><HasChanged>true</HasChanged><PictureData>YWJj</PictureData></GetUserPhotoResponseMessage>`)
		} else {
			fmt.Fprint(w, `<ResolveNamesResponse><ResponseMessages><ResolveNamesResponseMessage ResponseClass="Warning"><ResponseCode>ErrorNameResolutionMultipleResults</ResponseCode><ResolutionSet><Resolution><Mailbox><EmailAddress>different@example.org</EmailAddress><Name>Someone else</Name></Mailbox></Resolution><Resolution><Mailbox><EmailAddress>/o=domain</EmailAddress><RoutingType>EX</RoutingType></Mailbox><Contact><DisplayName>Анна</DisplayName><EmailAddresses><Entry>SMTP:A@example.org</Entry></EmailAddresses><JobTitle>Архитектор</JobTitle><CompanyName>Проект</CompanyName><Department>Отдел</Department><PhoneNumbers><Entry Key="HomePhone">private</Entry><Entry Key="BusinessPhone">123</Entry></PhoneNumbers></Contact></Resolution></ResolutionSet></ResolveNamesResponseMessage></ResponseMessages></ResolveNamesResponse>`)
		}
		fmt.Fprint(w, "</Body></Envelope>")
	}))
	defer srv.Close()
	c, err := NewClient(Config{URL: srv.URL + "/EWS/Exchange.asmx", Auth: AuthBasic, Login: "office@example.org", Password: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if p, err := c.SenderContact(ctx, "unknown@example.org"); err != nil || p != nil {
		t.Fatalf("fuzzy match %+v %v", p, err)
	}
	p, err := c.SenderContact(ctx, "a@example.org")
	if err != nil || p == nil || p.Name != "Анна" || p.Job != "Архитектор" || p.Company != "Проект" || p.Department != "Отдел" || p.Phone != "123" {
		t.Fatal(p, err)
	}
	if b, err := c.UserPhoto(ctx, "a@example.org"); err != nil || string(b) != "abc" {
		t.Fatal(b, err)
	}
	if _, err := c.UserPhoto(ctx, "not an address"); err == nil {
		t.Fatal("missing validation")
	}
}

func TestSenderDirectoryDoesNotFollowRedirect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/EWS/Exchange.asmx" {
			t.Error("left configured endpoint")
			w.WriteHeader(403)
			return
		}
		http.Redirect(w, r, "/other", http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	c, err := NewClient(Config{URL: srv.URL + "/EWS/Exchange.asmx", Auth: AuthBasic, Login: "office@example.org", Password: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.UserPhoto(context.Background(), "a@example.org"); err == nil {
		t.Fatal("redirect accepted")
	}
	if _, err = c.SenderContact(context.Background(), "a@example.org"); err == nil {
		t.Fatal("redirect accepted")
	}
}

func TestMergedLocalDay(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	for _, day := range []time.Time{time.Date(2026, 3, 29, 0, 0, 0, 0, loc), time.Date(2026, 10, 25, 0, 0, 0, 0, loc)} {
		end := day.AddDate(0, 0, 1)
		var r busyResponse
		r.Class.Status = "Success"
		r.Class.Code = "NoError"
		r.Slots = strings.Repeat("0", int(end.Sub(day)/(15*time.Minute)))
		got := r.daySlots(day, end)
		if len(got) != 96 || got[7:13] != "044440" || got[95] != '0' {
			t.Fatal(day, got)
		}
		r.Class.Status = "Error"
		if r.daySlots(day, end) != strings.Repeat("4", 96) {
			t.Fatal("unavailable day shown as free")
		}
	}
}

func TestAvailabilityPartialBatch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		n := strings.Count(string(data), "<t:MailboxData>")
		if n == 8 {
			http.Error(w, "service unavailable", 503)
			return
		}
		fmt.Fprint(w, "<Envelope><Body><GetUserAvailabilityResponse><FreeBusyResponseArray>")
		for range n {
			fmt.Fprint(w, `<FreeBusyResponse><ResponseMessage ResponseClass="Success"><ResponseCode>NoError</ResponseCode></ResponseMessage><FreeBusyView><MergedFreeBusy>0000</MergedFreeBusy></FreeBusyView></FreeBusyResponse>`)
		}
		fmt.Fprint(w, "</FreeBusyResponseArray></GetUserAvailabilityResponse></Body></Envelope>")
	}))
	defer srv.Close()
	c, err := NewClient(Config{URL: srv.URL + "/EWS/Exchange.asmx", Auth: AuthBasic, Login: "office@example.org", Password: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	var emails []string
	for i := range 40 {
		emails = append(emails, fmt.Sprintf("test%d@example.org", i))
	}
	t0 := time.Now()
	out, err := c.Availability(t.Context(), emails, t0, t0.Add(time.Hour))
	if err != nil || len(out) != 40 || out[31] != "Свободен" || out[32] != unknownBusy || out[39] != unknownBusy {
		t.Fatal(err, out)
	}
}
