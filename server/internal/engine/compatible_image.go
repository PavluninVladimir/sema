package engine

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

const imageConnection = "images.connection"

func (e *Engine) ImageConnection() string { return e.store.Setting(imageConnection, "") }
func (e *Engine) imageConfig(name string) (ModelConf, error) {
	c, ok := e.modelConfOf(name)
	if !ok || !e.hasProvider(name) || !CompatibleImage(c.Type, c.BaseURL, c.Model) {
		return ModelConf{}, fmt.Errorf("выберите подключённую модель для рисования")
	}
	return c, nil
}
func (e *Engine) SelectImageConnection(name string) error {
	if _, err := e.imageConfig(name); err != nil {
		return err
	}
	return e.store.SetSetting(imageConnection, name)
}

func (e *Engine) drawCompatible(ctx context.Context, name, description, consumer string) (*ImageReady, error) {
	c, err := e.imageConfig(name)
	if err != nil {
		return nil, err
	}
	if ok, _ := e.outsideCut(e.ModelIsCloud(name), sentClass(description), ""); !ok {
		return nil, fmt.Errorf("описание недоступно выбранной модели")
	}
	payload, _ := json.Marshal(map[string]any{"model": c.Model, "prompt": description, "n": 1})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(c.BaseURL, "/")+"/images/generations", bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("проверьте адрес модели")
	}
	req.Header.Set("Content-Type", "application/json")
	if key := e.keyFor(c); key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	client := http.Client{Timeout: 3 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	start := time.Now()
	usage := &store.UsageRow{Consumer: consumer, Kind: "image", Model: name}
	sent := &store.SentRow{At: start.Format(time.RFC3339), Consumer: consumer, Model: name, Outside: e.ModelIsRemote(name), Untrusted: !e.ModelIsTrusted(name), Kind: "image", Class: sentClass(description)}
	defer func() {
		usage.Seconds = time.Since(start).Seconds()
		sent.Seconds = usage.Seconds
		sent.OK = usage.OK
		_ = e.store.AddUsage(usage)
		_ = e.store.AddSent(sent)
	}()
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("модель рисования не ответила")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("сервер рисования вернул HTTP %d", resp.StatusCode)
	}
	var result struct {
		Data []struct {
			Content string `json:"b64_json"`
		} `json:"data"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(&result) != nil || len(result.Data) == 0 || result.Data[0].Content == "" {
		return nil, fmt.Errorf("модель не вернула изображение в формате b64_json")
	}
	data, err := base64.StdEncoding.DecodeString(result.Data[0].Content)
	mime := http.DetectContentType(data)
	if err != nil || (mime != "image/png" && mime != "image/jpeg" && mime != "image/webp") {
		return nil, fmt.Errorf("не удалось прочитать изображение")
	}
	usage.OK = true
	file, _, err := e.AddFile(ctx, "картинка-"+time.Now().Format("20060102-150405")+imageExt(mime), mime, data, FileSource{Kind: "module", Ref: consumer}, nil)
	if err != nil {
		return nil, err
	}
	return &ImageReady{File: file, Model: ImageModel{Endpoint: c.Model}}, nil
}

func CompatibleImage(kind, base, id string) bool {
	u, err := url.Parse(base)
	return kind == "openai" && ImageGenerator(id) && err == nil && u.Hostname() != "" && u.User == nil && u.RawQuery == "" && u.Fragment == "" && (coreLoopback(base) || u.Scheme == "https")
}
