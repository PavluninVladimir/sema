package vaultv3

import (
	"bytes"
	"crypto/sha256"
	"testing"
)

func TestRecoveryAndRotation(t *testing.T) {
	p, q, data := []byte("synthetic-a"), []byte("synthetic-b"), []byte("synthetic protected note")
	b, a, k, e := Create("one", p, data)
	if e != nil || len(k) != 32 || bytes.Contains(b, data) || bytes.Contains(b, k) {
		t.Fatal("create")
	}
	check := func(b []byte, a Anchor, p []byte) {
		t.Helper()
		d, e := Open("one", a, b, p)
		if e != nil || !bytes.Equal(d, data) {
			t.Fatal("open")
		}
	}
	check(b, a, p)
	if _, e := Open("two", a, b, p); e != ErrInvalid {
		t.Fatal("space")
	}
	if _, e := Open("one", a, b, q); e != ErrInvalid {
		t.Fatal("password")
	}
	b2, a2, k2, e := Recover("one", a, b, k, q)
	if e != nil || a2.Revision != 2 || bytes.Equal(k, k2) {
		t.Fatal("recover")
	}
	check(b2, a2, q)
	if _, e := Open("one", a2, b, p); e != ErrInvalid {
		t.Fatal("rollback")
	}
	if _, _, _, e := Recover("one", a2, b2, k, p); e != ErrInvalid {
		t.Fatal("stale key")
	}
	b3, a3, k3, e := Rotate("one", a2, b2, q, p)
	if e != nil || a3.Revision != 3 || bytes.Equal(k2, k3) {
		t.Fatal("rotate")
	}
	check(b3, a3, p)
	if _, e := Open("one", a3, b3, q); e != ErrInvalid {
		t.Fatal("stale password")
	}
}
func TestAuthentication(t *testing.T) {
	b, a, k, e := Create("one", []byte("synthetic"), nil)
	if e != nil {
		t.Fatal(e)
	}
	for i := range b {
		c := bytes.Clone(b)
		c[i] ^= 1
		// Exercise authentication independently of the external digest check.
		a.Digest = sha256.Sum256(c)
		if d, e := open("one", a, c, k, true); e != ErrInvalid || d != nil {
			t.Fatalf("modified byte %d", i)
		}
		if _, e := Open("one", a, b[:i], nil); e != ErrInvalid {
			t.Fatal("truncated")
		}
	}
	if _, _, _, e := Create("one", nil, nil); e != ErrInvalid {
		t.Fatal("empty password")
	}
	if _, _, _, e := seal("one", 0, k, nil); e != ErrInvalid {
		t.Fatal("revision wrap")
	}
}
