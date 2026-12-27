package mail

import (
	"bufio"
	"context"
	"fmt"
	"github.com/emersion/go-imap/v2/imapclient"
	"net"
	"strings"
	"testing"
	"time"
)

func TestDeskIMAPIdle(t *testing.T) {
	a, b := net.Pipe()
	defer b.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	events := make(chan struct{}, 1)
	c := imapclient.New(a, &imapclient.Options{UnilateralDataHandler: &imapclient.UnilateralDataHandler{Mailbox: func(d *imapclient.UnilateralDataMailbox) {
		if d.NumMessages != nil && *d.NumMessages == 2 {
			events <- struct{}{}
		}
	}}})
	go func() {
		fmt.Fprint(b, "* PREAUTH [CAPABILITY IMAP4rev1 IDLE] OK\r\n")
		scan := bufio.NewScanner(b)
		for scan.Scan() {
			v := strings.Fields(scan.Text())
			if len(v) < 2 {
				return
			}
			switch v[1] {
			case "CAPABILITY":
				fmt.Fprintf(b, "* CAPABILITY IMAP4rev1 IDLE\r\n%s OK\r\n", v[0])
			case "EXAMINE":
				fmt.Fprintf(b, "* 1 EXISTS\r\n%s OK [READ-ONLY] OK\r\n", v[0])
			case "IDLE":
				fmt.Fprint(b, "+ idling\r\n* 2 EXISTS\r\n")
			default:
				return
			}
		}
	}()
	active := false
	_ = watchIdle(ctx, c, events, func() { active = true }, cancel)
	if !active || ctx.Err() != context.Canceled {
		t.Fatal("IDLE did not receive EXISTS", ctx.Err())
	}
}
