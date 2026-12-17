package api

import (
	"context"
	"embed"
	"io"
	"net/http"
	"time"

	"github.com/coder/websocket"
)

//go:embed phonebrowser/*
var phoneBrowser embed.FS

func (s *Server) handlePhoneMedia(w http.ResponseWriter, r *http.Request) {
	if !s.mayAdmin(r) || crossSite(r) {
		http.Error(w, "звук доступен владельцу", http.StatusForbidden)
		return
	}
	query := r.URL.Query()
	if query.Get("stream") != "1" {
		asset, contentType := "index.html", "text/html; charset=utf-8"
		switch query.Get("asset") {
		case "client":
			asset, contentType = "client.js", "text/javascript; charset=utf-8"
		case "worklet":
			asset, contentType = "worklet.js", "text/javascript; charset=utf-8"
		}
		body, err := phoneBrowser.ReadFile("phonebrowser/" + asset)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Type", contentType)
		_, _ = w.Write(body)
		return
	}
	call := query.Get("call")
	if call == "" || len(call) != 32 {
		http.Error(w, "выберите активный вызов", http.StatusBadRequest)
		return
	}
	who := s.auth.Identify(r)
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(2048)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	service := s.eng.Phone()
	takeCtx, done := context.WithTimeout(ctx, 4*time.Second)
	err = service.TakeOver(takeCtx, call)
	done()
	if err != nil {
		_ = conn.Close(websocket.StatusTryAgainLater, "звук ещё освобождается")
		return
	}
	audio, err := service.Client.Stream(ctx, call)
	if err != nil {
		_ = conn.Close(websocket.StatusPolicyViolation, "звук звонка недоступен")
		return
	}
	defer audio.Close()
	complete := make(chan struct{}, 2)
	go func() {
		defer func() { complete <- struct{}{} }()
		frame := make([]byte, 960)
		for {
			if _, err := io.ReadFull(audio, frame); err != nil {
				return
			}
			if err := conn.Write(ctx, websocket.MessageBinary, frame); err != nil {
				return
			}
		}
	}()
	go func() {
		defer func() { complete <- struct{}{} }()
		for {
			kind, data, err := conn.Read(ctx)
			if err != nil || kind != websocket.MessageBinary || len(data) == 0 || len(data)%2 != 0 {
				return
			}
			if _, err := audio.Write(data); err != nil {
				return
			}
		}
	}()
	poll := time.NewTicker(3 * time.Second)
	defer poll.Stop()
	for {
		select {
		case <-complete:
			return
		case <-ctx.Done():
			return
		case <-poll.C:
			if !s.liveAccessValid(r, who) {
				return
			}
		}
	}
}
