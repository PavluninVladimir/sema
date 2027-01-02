package mail

import (
	"errors"
	"io"
	"net"
	"testing"
)

func TestGuardedMailConnStopsAfterReassignment(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	denied := errors.New("mail source reassigned")
	var routeErr error
	conn := guardedMailConn{Conn: client, check: func() error { return routeErr }}
	received := make(chan string, 1)
	go func() {
		buf := make([]byte, len("allowed"))
		n, _ := io.ReadFull(server, buf)
		received <- string(buf[:n])
	}()
	if n, err := conn.Write([]byte("allowed")); n != len("allowed") || err != nil {
		t.Fatalf("authorized write = %d, %v", n, err)
	}
	if got := <-received; got != "allowed" {
		t.Fatalf("provider read %q", got)
	}
	routeErr = denied
	if n, err := conn.Write([]byte("blocked")); n != 0 || !errors.Is(err, denied) {
		t.Fatalf("blocked write = %d, %v", n, err)
	}
	if n, err := server.Read(make([]byte, 1)); n != 0 || !errors.Is(err, io.EOF) {
		t.Fatalf("provider read after reassignment = %d, %v", n, err)
	}
}
