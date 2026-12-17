package phone

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

const VoiceModel = "gpt-realtime-2.1-mini"
const voiceEndTool = "finish_phone_call"

var errVoiceFinished = errors.New("помощник завершил разговор")

type VoiceConfig struct {
	Key   string
	Facts string
}

type Voice struct {
	ws       *websocket.Conn
	greeting string
}

type voiceEvent struct {
	Type       string `json:"type"`
	Name       string `json:"name"`
	Delta      string `json:"delta"`
	Transcript string `json:"transcript"`
}

func ConnectVoice(ctx context.Context, conf VoiceConfig, direction, purpose string) (*Voice, error) {
	if conf.Key == "" {
		return nil, errors.New("настройте ключ OpenAI для звонков")
	}
	endpoint := url.URL{Scheme: "wss", Host: "api.openai.com", Path: "/v1/realtime",
		RawQuery: url.Values{"model": {VoiceModel}}.Encode()}
	return connectVoice(ctx, endpoint.String(), conf, direction, purpose)
}

func connectVoice(ctx context.Context, endpoint string, conf VoiceConfig, direction, purpose string) (*Voice, error) {
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	dialCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	ws, resp, err := websocket.Dial(dialCtx, endpoint, &websocket.DialOptions{
		HTTPClient: client, HTTPHeader: http.Header{"Authorization": {"Bearer " + conf.Key}},
	})
	if err != nil {
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		return nil, errors.New("голосовой API OpenAI недоступен")
	}
	ws.SetReadLimit(1 << 20)
	format := map[string]any{"type": "audio/pcm", "rate": SampleRate}
	instructions := "Ты Сёма, голосовой помощник владельца. Говори короткими репликами, отвечай по-русски, если собеседник не попросит иначе. " +
		"Отвечай по разрешённым сведениям. Про недостающие сведения скажи, что нужно уточнить у владельца. " +
		"Принимай вопросы и сообщения. Не представляйся владельцем. " +
		"Когда собеседник подтвердил, что разговор закончен, сначала попрощайся голосом, затем вызови finish_phone_call.\n" +
		"Разрешённые сведения:\n" + conf.Facts
	greeting := "Здравствуйте, я Сёма, голосовой ИИ-помощник владельца телефона. Разговор записывается."
	if direction == "outgoing" {
		instructions += "\nЦель исходящего звонка:\n" + purpose
		greeting += "\nЗатем коротко объясни цель исходящего звонка своими словами."
	} else {
		greeting += " Чем могу помочь?"
	}
	update := map[string]any{
		"type": "session.update",
		"session": map[string]any{
			"type": "realtime", "instructions": instructions, "output_modalities": []string{"audio"},
			"tools": []map[string]any{{
				"type": "function", "name": voiceEndTool,
				"description": "Закончить вызов после прощания, если собеседник подтвердил завершение разговора.",
				"parameters":  map[string]any{"type": "object", "properties": map[string]any{}},
			}},
			"audio": map[string]any{
				"input": map[string]any{
					"format": format, "transcription": map[string]string{"model": "gpt-realtime-whisper"},
					"turn_detection": map[string]any{"type": "server_vad", "create_response": true, "interrupt_response": true},
				},
				"output": map[string]any{"format": format, "voice": "marin"},
			},
		},
	}
	if err := wsjson.Write(dialCtx, ws, update); err == nil {
		for {
			var event voiceEvent
			if err := wsjson.Read(dialCtx, ws, &event); err != nil || event.Type == "error" {
				break
			}
			if event.Type == "session.updated" {
				return &Voice{ws: ws, greeting: greeting}, nil
			}
		}
	}
	_ = ws.CloseNow()
	return nil, errors.New("OpenAI не подтвердил настройки голосового сеанса")
}

func (v *Voice) Close() { _ = v.ws.CloseNow() }

func (v *Voice) Talk(ctx context.Context, audio io.ReadWriteCloser, rec *Recording) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer v.Close()
	defer audio.Close()
	if err := wsjson.Write(ctx, v.ws, map[string]any{"type": "response.create", "response": map[string]string{
		"instructions": "Скажи один раз это приветствие: " + v.greeting,
	}}); err != nil {
		return err
	}
	greets := make(chan struct{})
	result := make(chan error, 2)
	go func() { result <- v.sendAudio(ctx, audio, rec, greets) }()
	go func() { result <- v.receiveAudio(ctx, audio, rec, greets) }()
	err := <-result
	cancel()
	v.Close()
	_ = audio.Close()
	<-result
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, context.Canceled) || errors.Is(err, io.ErrClosedPipe) {
		return nil
	}
	return err
}

func (v *Voice) sendAudio(ctx context.Context, audio io.Reader, rec *Recording, greet <-chan struct{}) error {
	chunk := make([]byte, 960)
	announced := false
	for {
		n, readErr := io.ReadFull(audio, chunk)
		if n == 0 {
			return readErr
		}
		if !announced {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-greet:
				announced = true
			default:
				if readErr != nil {
					return readErr
				}
				continue
			}
		}
		data := chunk[:n-n%2]
		if err := rec.Audio(false, data); err != nil {
			return err
		}
		if readErr != nil {
			return readErr
		}
		if err := wsjson.Write(ctx, v.ws, map[string]string{"type": "input_audio_buffer.append",
			"audio": base64.StdEncoding.EncodeToString(data)}); err != nil {
			return err
		}
	}
}

func (v *Voice) receiveAudio(ctx context.Context, audio io.Writer, rec *Recording, greet chan struct{}) error {
	announced, greetAudio, finished := false, false, false
	var playbackUntil time.Time
	for {
		var event voiceEvent
		if err := wsjson.Read(ctx, v.ws, &event); err != nil {
			return err
		}
		switch event.Type {
		case "response.output_audio.delta":
			pcm, err := base64.StdEncoding.DecodeString(event.Delta)
			if err != nil || len(pcm)%2 != 0 {
				return errors.New("голосовой API вернул повреждённый звук")
			}
			if err := waitForPlayback(ctx, playbackUntil.Add(-150*time.Millisecond)); err != nil {
				return err
			}
			if _, err := audio.Write(pcm); err != nil {
				return err
			}
			if now := time.Now(); playbackUntil.Before(now) {
				playbackUntil = now
			}
			playbackUntil = playbackUntil.Add(time.Duration(len(pcm)) * time.Second / (2 * SampleRate))
			greetAudio = greetAudio || len(pcm) > 0
			if err := rec.Audio(true, pcm); err != nil {
				return err
			}
		case "conversation.item.input_audio_transcription.completed", "response.output_audio_transcript.done":
			if text := strings.TrimSpace(event.Transcript); text != "" {
				speaker := "Собеседник"
				if event.Type == "response.output_audio_transcript.done" {
					speaker = "Сёма"
				}
				if err := rec.Transcript(speaker, text); err != nil {
					return err
				}
			}
		case "response.function_call_arguments.done":
			finished = announced && event.Name == voiceEndTool
		case "response.done":
			if !announced {
				if !greetAudio {
					return errors.New("голосовой API не произнёс приветствие")
				}
				if err := waitForPlayback(ctx, playbackUntil); err != nil {
					return err
				}
				close(greet)
				announced = true
			}
			if finished {
				if err := waitForPlayback(ctx, playbackUntil.Add(150*time.Millisecond)); err != nil {
					return err
				}
				return errVoiceFinished
			}
		case "conversation.item.input_audio_transcription.failed":
			if err := rec.Transcript("Сёма", "Не удалось распознать часть разговора. Звук есть в записи."); err != nil {
				return err
			}
		case "error":
			return errors.New("голосовой API прервал разговор")
		}
	}
}

func waitForPlayback(ctx context.Context, until time.Time) error {
	if !until.After(time.Now()) {
		return ctx.Err()
	}
	timer := time.NewTimer(time.Until(until))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
