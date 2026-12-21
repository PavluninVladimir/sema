package ews

import (
	"bufio"
	"bytes"
	"context"
	"log"
	"net"
	"sync"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-message/textproto"
)

// Connect проверяет вход в Exchange и возвращает соединение, по которому
// с переходником говорит обычный клиент IMAP. Закрытие соединения гасит и
// встроенный сервер.
//
// Вход проверяется до первой команды IMAP: неверный пароль должен прийти
// ошибкой ErrLoginRefused сразу, а не текстом NO посреди разбора почты.
func Connect(ctx context.Context, cfg Config, opts Options) (net.Conn, error) {
	c, err := NewClient(cfg)
	if err != nil {
		return nil, err
	}
	if _, err := c.GetFolders(ctx, FolderInbox); err != nil {
		return nil, err
	}
	return serve(c, opts), nil
}

// serve поднимает встроенный сервер на одно соединение. Срок ctx из
// Connect — только на проверку входа: сеанс живёт, пока открыто
// соединение, а каждый запрос ограничен сроком клиента (Config.Timeout).
func serve(c *Client, opts Options) net.Conn {
	ctx, cancel := context.WithCancel(context.Background())
	client, server := net.Pipe()
	srv := imapserver.New(&imapserver.Options{
		NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			return newGateway(ctx, c, opts), nil, nil
		},
		// UIDPLUS не объявляем: номер письма в папке назначения появится
		// при её выборе, а не в ответе на перенос
		Caps:         imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapMove: {}, imap.CapListStatus: {}},
		InsecureAuth: true, // соединение в памяти процесса, а не по сети
		Logger:       prefixLogger{},
	})
	ln := &oneConn{conn: server, done: make(chan struct{})}
	go func() { _ = srv.Serve(ln) }()
	return &pipeConn{Conn: client, stop: func() { cancel(); _ = srv.Close() }}
}

type prefixLogger struct{}

func (prefixLogger) Printf(format string, args ...any) { log.Printf("ews: "+format, args...) }

// oneConn — слушатель, который отдаёт одно соединение и ждёт закрытия.
type oneConn struct {
	mu   sync.Mutex
	conn net.Conn
	done chan struct{}
	once sync.Once
}

func (l *oneConn) Accept() (net.Conn, error) {
	l.mu.Lock()
	c := l.conn
	l.conn = nil
	l.mu.Unlock()
	if c != nil {
		return c, nil
	}
	<-l.done
	return nil, net.ErrClosed
}

func (l *oneConn) Close() error {
	l.once.Do(func() { close(l.done) })
	return nil
}

func (l *oneConn) Addr() net.Addr { return pipeAddr{} }

type pipeAddr struct{}

func (pipeAddr) Network() string { return "pipe" }
func (pipeAddr) String() string  { return "ews" }

type pipeConn struct {
	net.Conn
	once sync.Once
	stop func()
}

func (p *pipeConn) Close() error {
	err := p.Conn.Close()
	p.once.Do(func() { go p.stop() })
	return err
}

// headerOf — заголовок письма из MIME.
func headerOf(raw []byte) textproto.Header {
	h, _ := textproto.ReadHeader(bufio.NewReader(bytes.NewReader(raw)))
	return h
}
