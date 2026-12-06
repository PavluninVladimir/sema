package mail

import (
	"bufio"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"
)

func TestSMTPFinalResult(t *testing.T) {
	for _, tt := range []struct {
		name, response     string
		wantError, unknown bool
	}{
		{name: "accepted", response: "250 accepted"},
		{name: "rejected", response: "550 rejected", wantError: true},
		{name: "disconnected", wantError: true, unknown: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client, server := net.Pipe()
			defer client.Close()
			_ = client.SetDeadline(time.Now().Add(4 * time.Second))
			done := make(chan error, 1)
			go func() {
				defer server.Close()
				in := bufio.NewReader(server)
				write := func(line string) error {
					_, err := fmt.Fprint(server, line+"\r\n")
					return err
				}
				scenario := func() error {
					if err := write("220 smtp.example.test ready"); err != nil {
						return err
					}
					for _, step := range []struct{ command, reply string }{
						{"EHLO", "250 localhost"}, {"MAIL FROM:", "250 ok"},
						{"RCPT TO:", "250 ok"}, {"DATA", "354 start mail input"},
					} {
						line, err := in.ReadString('\n')
						if err != nil || !strings.HasPrefix(line, step.command) {
							return fmt.Errorf("ожидалась команда %q, получили %q: %v", step.command, line, err)
						}
						if err := write(step.reply); err != nil {
							return err
						}
					}
					for {
						line, err := in.ReadString('\n')
						if err != nil {
							return err
						}
						if line == ".\r\n" {
							break
						}
					}
					if tt.response != "" {
						return write(tt.response)
					}
					return nil
				}
				done <- scenario()
			}()
			err := sendSMTP(client, SMTPConf{Host: "smtp.example.test"}, "sender@example.test",
				[]string{"to@example.test"}, []byte("Subject: test\r\n\r\nbody\r\n"))
			if (err != nil) != tt.wantError || errors.Is(err, ErrSMTPUnknown) != tt.unknown {
				t.Fatalf("результат SMTP: %v", err)
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		})
	}
}
