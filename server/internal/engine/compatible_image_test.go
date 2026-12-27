package engine

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCompatibleImageRoute(t *testing.T) {
	e, _ := newTestEngine(t, "", nil)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Model, Prompt string }
		if json.NewDecoder(r.Body).Decode(&body) != nil || body.Model != "flux.1" || body.Prompt != "лес" || r.URL.Path != "/v1/images/generations" {
			t.Error("wrong route")
		}
		fmt.Fprint(w, `{"data":[{"b64_json":"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="}]}`)
	}))
	defer srv.Close()
	if err := e.AddModel(ModelConf{Name: "local-art", Model: "flux.1", BaseURL: srv.URL + "/v1", Type: "openai"}); err != nil {
		t.Fatal(err)
	}
	if err := e.SelectImageConnection("local-art"); err != nil {
		t.Fatal(err)
	}
	image, err := e.DrawImage(t.Context(), "лес")
	if err != nil || image.File == nil || image.File.MIME != "image/png" {
		t.Fatal(err)
	}
}
