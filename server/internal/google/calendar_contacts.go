package google

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

type AddressContact struct {
	Name   string
	Emails []string
	Phones []string
}

// AddressBook читает личные контакты подключённой учётной записи.
func (o *OAuth) AddressBook(ctx context.Context) ([]AddressContact, error) {
	return addressBook(ctx, "https://people.googleapis.com/v1/people/me/connections", o.AccessToken, oauthHTTP)
}

func addressBook(ctx context.Context, endpoint string, token func(context.Context) (string, error), client *http.Client) ([]AddressContact, error) {
	bearer, err := token(ctx)
	if err != nil {
		return nil, err
	}
	query := url.Values{"personFields": {"names,emailAddresses,phoneNumbers"}, "pageSize": {"500"}}
	var contacts []AddressContact
	for range 40 {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"?"+query.Encode(), nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+bearer)
		var page struct {
			Connections []struct {
				Names                        []struct{ DisplayName string }
				EmailAddresses, PhoneNumbers []struct{ Value string }
			}
			NextPageToken string
		}
		response, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		if response.StatusCode != http.StatusOK {
			response.Body.Close()
			return nil, fmt.Errorf("адресная книга Google вернула HTTP %d", response.StatusCode)
		}
		err = json.NewDecoder(io.LimitReader(response.Body, 4<<20)).Decode(&page)
		response.Body.Close()
		if err != nil {
			return nil, err
		}
		for _, record := range page.Connections {
			c := AddressContact{}
			if len(record.Names) > 0 {
				c.Name = strings.TrimSpace(record.Names[0].DisplayName)
			}
			for _, email := range record.EmailAddresses {
				if email.Value != "" {
					c.Emails = append(c.Emails, email.Value)
				}
			}
			for _, phone := range record.PhoneNumbers {
				if phone.Value != "" {
					c.Phones = append(c.Phones, phone.Value)
				}
			}
			if c.Name != "" || len(c.Emails) > 0 || len(c.Phones) > 0 {
				contacts = append(contacts, c)
			}
		}
		if page.NextPageToken == "" {
			return contacts, nil
		}
		query.Set("pageToken", page.NextPageToken)
	}
	return nil, fmt.Errorf("слишком много страниц адресной книги")
}
