package mail

import (
	"context"
	"crypto/tls"
	"net"
	"time"

	"github.com/emersion/go-imap/v2/imapclient"
)

type guardedMailConn struct {
	net.Conn
	check func() error
}

func (c guardedMailConn) Write(data []byte) (int, error) {
	if err := c.check(); err != nil {
		_ = c.Conn.Close()
		return 0, err
	}
	return c.Conn.Write(data)
}

func dialIMAPClient(addr string, options *imapclient.Options, check func() error) (*imapclient.Client, error) {
	if check == nil {
		return imapclient.DialTLS(addr, options)
	}
	if err := check(); err != nil {
		return nil, err
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	dialer := &net.Dialer{Timeout: 30 * time.Second}
	tlsConfig := &tls.Config{ServerName: host, NextProtos: []string{"imap"}}
	if options != nil && options.Dialer != nil {
		dialer = options.Dialer
	}
	if options != nil && options.TLSConfig != nil {
		tlsConfig = options.TLSConfig.Clone()
		if tlsConfig.ServerName == "" {
			tlsConfig.ServerName = host
		}
		if tlsConfig.NextProtos == nil {
			tlsConfig.NextProtos = []string{"imap"}
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	raw, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	conn := tls.Client(guardedMailConn{Conn: raw, check: check}, tlsConfig)
	if err := conn.HandshakeContext(ctx); err != nil {
		_ = raw.Close()
		return nil, err
	}
	return imapclient.New(conn, options), nil
}
