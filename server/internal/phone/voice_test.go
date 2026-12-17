package phone

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func TestVoiceArchivesBothSidesAndFinishesCall(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	pcm := bytes.Repeat([]byte{0x21, 0x01}, 480)
	transmit := base64.StdEncoding.EncodeToString(pcm)
	heard := make(chan string, 1)
	started := make(chan struct{})
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.CloseNow()
		var update map[string]any
		if err := wsjson.Read(ctx, ws, &update); err != nil || update["type"] != "session.update" {
			return
		}
		if err := wsjson.Write(ctx, ws, voiceEvent{Type: "session.updated"}); err != nil {
			return
		}
		var opener map[string]any
		if err := wsjson.Read(ctx, ws, &opener); err != nil || opener["type"] != "response.create" {
			return
		}
		for _, event := range []voiceEvent{
			{Type: "response.output_audio.delta", Delta: transmit},
			{Type: "response.output_audio_transcript.done", Transcript: "Разговор записывается."},
			{Type: "response.done"},
		} {
			if err := wsjson.Write(ctx, ws, event); err != nil {
				return
			}
		}
		close(started)
		var input map[string]string
		if err := wsjson.Read(ctx, ws, &input); err != nil {
			return
		}
		heard <- input["audio"]
		for _, event := range []voiceEvent{
			{Type: "conversation.item.input_audio_transcription.completed", Transcript: "Спасибо за звонок."},
			{Type: "response.function_call_arguments.done", Name: voiceEndTool},
			{Type: "response.done"},
		} {
			if err := wsjson.Write(ctx, ws, event); err != nil {
				return
			}
		}
		<-ctx.Done()
	}))
	defer endpoint.Close()
	voice, err := connectVoice(ctx, endpoint.URL, VoiceConfig{Key: "test"}, "outgoing", "Уточнить время встречи")
	if err != nil {
		t.Fatal(err)
	}
	defer voice.Close()
	journal := Journal{Dir: t.TempDir()}
	rec, err := journal.Start("outgoing", "+12025550123", "Уточнить время встречи")
	if err != nil {
		t.Fatal(err)
	}
	internal, external := net.Pipe()
	defer external.Close()
	_ = external.SetDeadline(time.Now().Add(4 * time.Second))
	result := make(chan error, 1)
	go func() { result <- voice.Talk(ctx, internal, rec) }()
	received := make([]byte, len(pcm))
	if _, err := io.ReadFull(external, received); err != nil || !bytes.Equal(received, pcm) {
		t.Fatalf("звук Сёмы: %x, %v", received[:min(6, len(received))], err)
	}
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	// Первые фрагменты приходят во время объявления и отбрасываются.
	for {
		select {
		case data := <-heard:
			if data != transmit {
				t.Fatal("голосовой сервер получил другой звук")
			}
			goto transmitted
		default:
		}
		if _, err := external.Write(pcm); err != nil {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
	}
transmitted:
	if err := <-result; !errors.Is(err, errVoiceFinished) {
		t.Fatalf("разговор не завершён голосовым помощником: %v", err)
	}
	if err := rec.Finish(); err != nil {
		t.Fatal(err)
	}
	entries, err := journal.List()
	if len(entries) != 1 || err != nil || entries[0].Purpose != "Уточнить время встречи" {
		t.Fatalf("журнал: %+v, %v", entries, err)
	}
	for _, name := range []string{"caller.wav", "sema.wav", "transcript.txt"} {
		path, err := journal.Attachment(entries[0].ID, name)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if name == "transcript.txt" {
			if !strings.Contains(string(raw), "Сёма\nРазговор записывается.") ||
				!strings.Contains(string(raw), "Собеседник\nСпасибо за звонок.") {
				t.Fatalf("расшифровка: %s", raw)
			}
			continue
		}
		if len(raw) < 44+len(pcm) || string(raw[:4]) != "RIFF" ||
			int(binary.LittleEndian.Uint32(raw[40:44])) != len(raw)-44 || !bytes.Equal(raw[44:44+len(pcm)], pcm) {
			t.Fatalf("повреждённый файл %s", name)
		}
	}
	cancel()
}
