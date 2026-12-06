package google

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

const CalendarRefreshKey = "calendar.google.refresh_token"

const calendarScope = "openid email https://www.googleapis.com/auth/calendar.events https://www.googleapis.com/auth/calendar.calendarlist.readonly https://www.googleapis.com/auth/contacts.readonly"

type CalendarConsent struct {
	State, Verifier, Callback string
}

func CalendarOAuth(id, secret string, store TokenStore) *OAuth {
	return &OAuth{ClientID: id, ClientSecret: secret, Store: store, refreshKey: CalendarRefreshKey}
}

func (o *OAuth) BeginCalendarConsent(callback, email string) (string, CalendarConsent) {
	c := CalendarConsent{State: rand.Text(), Verifier: rand.Text() + rand.Text(), Callback: callback}
	hash := sha256.Sum256([]byte(c.Verifier))
	return authEndpoint + "?" + url.Values{
		"client_id": {o.ClientID}, "redirect_uri": {callback}, "response_type": {"code"},
		"scope": {calendarScope}, "access_type": {"offline"}, "prompt": {"select_account consent"},
		"login_hint": {email},
		"state":      {c.State}, "code_challenge": {base64.RawURLEncoding.EncodeToString(hash[:])},
		"code_challenge_method": {"S256"},
	}.Encode(), c
}

func (o *OAuth) FinishCalendarConsent(ctx context.Context, consent CalendarConsent, code, email string) error {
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
	if err := matchCalendarIdentity(ctx, tok.AccessToken, email); err != nil {
		return err
	}
	return o.Store.SetSetting(CalendarRefreshKey, tok.RefreshToken)
}

func matchCalendarIdentity(ctx context.Context, token, wantEmail string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		"https://openidconnect.googleapis.com/v1/userinfo", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := oauthHTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	var profile struct {
		Email    string `json:"email"`
		Verified bool   `json:"email_verified"`
	}
	if res.StatusCode != http.StatusOK || json.NewDecoder(res.Body).Decode(&profile) != nil ||
		!profile.Verified || !strings.EqualFold(profile.Email, wantEmail) {
		return fmt.Errorf("выберите в Google ту же учётную запись, что в настройках почты")
	}
	return nil
}
