// Package phone связывает Сёму с телефонным профилем PipeWire на хосте.
package phone

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"time"
)

const SampleRate = 24000

type Call struct {
	ID     string `json:"id"`
	State  string `json:"state"`
	Number string `json:"number"`
}

type Status struct {
	Connected       bool   `json:"connected"`
	AudioConfigured bool   `json:"audio_configured"`
	Calls           []Call `json:"calls"`
}

type Client struct{ Socket string }

type request struct {
	Action string `json:"action"`
	ID     string `json:"id,omitempty"`
	Number string `json:"number,omitempty"`
}

type reply struct {
	Status
	ID    string `json:"id"`
	Rate  int    `json:"rate"`
	Error string `json:"error"`
}

type Audio struct {
	net.Conn
	reader *bufio.Reader
	stop   func() bool
}

func (a *Audio) Read(data []byte) (int, error) { return a.reader.Read(data) }

func (a *Audio) Close() error {
	a.stop()
	return a.Conn.Close()
}

func (c Client) open(ctx context.Context, req request) (reply, *Audio, error) {
	if c.Socket == "" {
		return reply{}, nil, errors.New("служба телефона не настроена")
	}
	dial := net.Dialer{Timeout: 2 * time.Second}
	conn, err := dial.DialContext(ctx, "unix", c.Socket)
	if err != nil {
		return reply{}, nil, errors.New("служба телефона недоступна")
	}
	reader := bufio.NewReaderSize(conn, 8192)
	stream := &Audio{Conn: conn, reader: reader, stop: context.AfterFunc(ctx, func() { _ = conn.Close() })}
	var result reply
	if err := conn.SetDeadline(time.Now().Add(12 * time.Second)); err == nil {
		if err = json.NewEncoder(conn).Encode(req); err == nil {
			var line []byte
			if line, err = reader.ReadSlice('\n'); err == nil {
				err = json.Unmarshal(line, &result)
			}
		}
		if err == nil && result.Error == "" {
			if err = conn.SetDeadline(time.Time{}); err == nil {
				return result, stream, nil
			}
		}
	}
	_ = stream.Close()
	if result.Error != "" {
		return reply{}, nil, errors.New(result.Error)
	}
	return reply{}, nil, errors.New("служба телефона не подтвердила команду")
}

func (c Client) control(ctx context.Context, req request) (reply, error) {
	result, conn, err := c.open(ctx, req)
	if err == nil {
		_ = conn.Close()
	}
	return result, err
}

func (c Client) Status(ctx context.Context) (Status, error) {
	result, err := c.control(ctx, request{Action: "status"})
	return result.Status, err
}

func (c Client) CheckAudio(ctx context.Context) error {
	_, err := c.control(ctx, request{Action: "probe_audio"})
	return err
}

func (c Client) Dial(ctx context.Context, number string) (string, error) {
	result, err := c.control(ctx, request{Action: "dial", Number: number})
	if err == nil && !journalID.MatchString(result.ID) {
		return "", errors.New("служба телефона не вернула номер вызова")
	}
	return result.ID, err
}

func (c Client) Answer(ctx context.Context, id string) error {
	_, err := c.control(ctx, request{Action: "answer", ID: id})
	return err
}

func (c Client) Hangup(ctx context.Context, id string) error {
	_, err := c.control(ctx, request{Action: "hangup", ID: id})
	return err
}

func (c Client) Stream(ctx context.Context, id string) (*Audio, error) {
	result, conn, err := c.open(ctx, request{Action: "audio", ID: id})
	if err != nil {
		return nil, err
	}
	if result.Rate != SampleRate {
		_ = conn.Close()
		return nil, errors.New("служба телефона использует неподдерживаемый формат звука")
	}
	return conn, nil
}
