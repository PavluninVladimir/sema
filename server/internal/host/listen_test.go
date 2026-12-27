package host

import (
	"net"
	"os"
	"path/filepath"
	"testing"
)

// Сокет — только владельцу, файл упавшего запуска убирается, живой сокет —
// занятый адрес, а чужой файл по тому же пути не стирается.
func TestListenSocket(t *testing.T) {
	dir, err := os.MkdirTemp("", "sock") // t.TempDir бывает длиннее предела пути сокета
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "s.sock")

	ln, err := Listen(SocketPrefix + path)
	if err != nil {
		t.Fatalf("сокет не открылся: %v", err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("права сокета %v, нужны 0600", fi.Mode().Perm())
	}
	if _, err := Listen(SocketPrefix + path); err == nil {
		t.Fatal("второй Сёма занял живой сокет")
	}
	c, err := net.Dial("unix", path)
	if err != nil {
		t.Fatalf("к сокету не подключиться: %v", err)
	}
	_ = c.Close()

	// упавший Сёма оставил файл: listener закрыт без удаления файла
	ul := ln.(*net.UnixListener)
	ul.SetUnlinkOnClose(false)
	_ = ul.Close()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("файл прошлого запуска должен был остаться для проверки: %v", err)
	}
	ln2, err := Listen(SocketPrefix + path)
	if err != nil {
		t.Fatalf("файл упавшего запуска не убрался: %v", err)
	}
	_ = ln2.Close()

	other := filepath.Join(dir, "plain")
	if err := os.WriteFile(other, []byte("не сокет"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Listen(SocketPrefix + other); err == nil {
		t.Fatal("обычный файл по пути сокета затёрт")
	}
	if b, _ := os.ReadFile(other); string(b) != "не сокет" {
		t.Fatal("обычный файл по пути сокета изменён")
	}
	if _, err := Listen(SocketPrefix); err == nil {
		t.Fatal("адрес без пути принят")
	}
}
