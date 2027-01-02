package host

import (
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"syscall"
	"time"
)

// Адрес прослушивания — порт («127.0.0.1:8765») или файл-сокет
// («unix:/путь/sema.sock»). Сокетом Сёма на Mac говорит со своим Сёмой без
// порта вовсе: к файлу с правами 0600 доходит только его владелец, а порт
// на петле открыт любой программе этой машины.

// SocketPrefix — приставка адреса-сокета.
const SocketPrefix = "unix:"

// SocketPath — путь сокета из адреса; ok=false — адрес не сокет.
func SocketPath(addr string) (string, bool) {
	if !strings.HasPrefix(addr, SocketPrefix) {
		return "", false
	}
	return strings.TrimPrefix(addr, SocketPrefix), true
}

// Listen слушает адрес: порт или файл-сокет.
func Listen(addr string) (net.Listener, error) {
	path, ok := SocketPath(addr)
	if !ok {
		return net.Listen("tcp", addr)
	}
	return listenSocket(path)
}

// listenSocket — сокет с правами 0600. Файл, оставшийся от упавшего Сёмы,
// убирается; живой сокет — занятый адрес (как занятый порт), а файл другого
// рода по этому пути не трогается вовсе.
func listenSocket(path string) (net.Listener, error) {
	if path == "" {
		return nil, errors.New("адрес-сокет без пути: нужен вид unix:/путь/sema.sock")
	}
	if fi, err := os.Lstat(path); err == nil {
		if fi.Mode()&os.ModeSocket == 0 {
			return nil, fmt.Errorf("%s — не сокет, а файл другого рода: Сёма его не трогает", path)
		}
		if c, err := net.DialTimeout("unix", path, time.Second); err == nil {
			_ = c.Close()
			return nil, &net.OpError{Op: "listen", Net: "unix", Addr: &net.UnixAddr{Name: path, Net: "unix"}, Err: syscall.EADDRINUSE}
		}
		if err := os.Remove(path); err != nil {
			return nil, fmt.Errorf("сокет прошлого запуска %s не убирается: %w", path, err)
		}
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	// по умолчанию сокет создаётся с правами по umask процесса; дверь — только
	// владельцу. Каталог данных и так закрыт (0700), это вторая защита
	if err := os.Chmod(path, 0o600); err != nil {
		_ = ln.Close()
		return nil, fmt.Errorf("права на сокет %s: %w", path, err)
	}
	return ln, nil
}
