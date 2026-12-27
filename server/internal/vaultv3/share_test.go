package vaultv3

import (
	"bytes"
	"crypto/hpke"
	"crypto/rand"
	"crypto/sha256"
	"github.com/cloudflare/circl/sign/mldsa/mldsa87"
	"testing"
)

func TestShare(t *testing.T) {
	pub, key, e := mldsa87.GenerateKey(rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	target, e := hpke.MLKEM1024().GenerateKey()
	if e != nil {
		t.Fatal(e)
	}
	other, _ := hpke.MLKEM1024().GenerateKey()
	stranger, _, _ := mldsa87.GenerateKey(rand.Reader)
	rows := []Record{{"demo", Note, 1, []byte("synthetic private note")}}
	confirm := func(p Transfer) bool { return p.Recipient == sha256.Sum256(target.PublicKey().Bytes()) }
	if _, e := Share("s", rows, key, other.PublicKey(), confirm); e == nil {
		t.Fatal("unconfirmed")
	}
	b, e := Share("s", rows, key, target.PublicKey(), confirm)
	if e != nil || bytes.Contains(b, rows[0].Value) {
		t.Fatal("seal", e)
	}
	calls := 0
	commit := func(p Transfer, data []byte) error {
		calls++
		rs, e := unpack(data)
		if e != nil || !bytes.Equal(rs["demo"].Value, rows[0].Value) {
			t.Fatal("payload")
		}
		return nil
	}
	for _, i := range []int{0, 6, prefixSize - 1, prefixSize + 12, len(b) - 1} {
		c := bytes.Clone(b)
		c[i] ^= 1
		if Receive("s", c, pub, target, commit) == nil {
			t.Fatal("modified")
		}
	}
	if Receive("s", b, stranger, target, commit) == nil || Receive("s", b, pub, other, commit) == nil || Receive("x", b, pub, target, commit) == nil || calls != 0 {
		t.Fatal("identity")
	}
	if Receive("s", b, pub, target, commit) != nil || calls != 1 {
		t.Fatal("open")
	}
}
