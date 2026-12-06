package google

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAddressBookReadsAllPages(t *testing.T) {
	var pages int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pages++
		if r.Header.Get("Authorization") != "Bearer local-fixture" || r.URL.Query().Get("personFields") == "" {
			t.Errorf("неверный запрос: %s", r.URL)
		}
		if r.URL.Query().Get("pageToken") == "" {
			fmt.Fprint(w, `{"connections":[{"names":[{"displayName":"Анна"}],"emailAddresses":[{"value":"anna@example.test"}]}],"nextPageToken":"next"}`)
			return
		}
		fmt.Fprint(w, `{"connections":[{"phoneNumbers":[{"value":"+10000000000"}]}]}`)
	}))
	defer server.Close()
	contacts, err := addressBook(t.Context(), server.URL, func(context.Context) (string, error) {
		return "local-fixture", nil
	}, server.Client())
	if err != nil || pages != 2 || len(contacts) != 2 || contacts[0].Name != "Анна" ||
		len(contacts[1].Phones) != 1 {
		t.Fatalf("адресная книга: %+v, %d, %v", contacts, pages, err)
	}
}
