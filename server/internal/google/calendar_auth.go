package google

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/url"
)

const CalendarRefreshKey = "calendar.google.refresh_token"

const calendarScope = "https://www.googleapis.com/auth/calendar.events https://www.googleapis.com/auth/calendar.calendarlist.readonly"

type CalendarConsent struct {
	State, Verifier, Callback string
}

func CalendarOAuth(id, secret string, store TokenStore) *OAuth {
	return &OAuth{ClientID: id, ClientSecret: secret, Store: store, refreshKey: CalendarRefreshKey}
}

func (o *OAuth) BeginCalendarConsent(callback string) (string, CalendarConsent) {
	c := CalendarConsent{State: rand.Text(), Verifier: rand.Text() + rand.Text(), Callback: callback}
	hash := sha256.Sum256([]byte(c.Verifier))
	return authEndpoint + "?" + url.Values{
		"client_id": {o.ClientID}, "redirect_uri": {callback}, "response_type": {"code"},
		"scope": {calendarScope}, "access_type": {"offline"}, "prompt": {"consent"},
		"state": {c.State}, "code_challenge": {base64.RawURLEncoding.EncodeToString(hash[:])},
		"code_challenge_method": {"S256"},
	}.Encode(), c
}

func (o *OAuth) FinishCalendarConsent(ctx context.Context, consent CalendarConsent, code string) error {
	tok, err := exchange(ctx, url.Values{
		"client_id": {o.ClientID}, "client_secret": {o.ClientSecret},
		"code": {code}, "redirect_uri": {consent.Callback}, "grant_type": {"authorization_code"},
		"code_verifier": {consent.Verifier},
	})
	if err != nil {
		return err
	}
	if tok.RefreshToken == "" {
		return fmt.Errorf("Google не вернул токен календаря")
	}
	return o.Store.SetSetting(CalendarRefreshKey, tok.RefreshToken)
}
