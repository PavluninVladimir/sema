package vaultv3

import (
	"encoding/base64"
	"google.golang.org/protobuf/encoding/protowire"
	"net/url"
	"testing"
)

func TestGoogle(t *testing.T) {
	link := func(i, kind byte) []byte {
		r := protowire.AppendBytes([]byte{10}, []byte("12345678901234567890"))
		r = append(r, 18, 1, 'A', 32, 1, 40, 2, 48, kind)
		raw := append(protowire.AppendBytes([]byte{10}, r), 16, 1, 24, 2, 32, i, 40, 42)
		return []byte("otpauth-migration://offline?data=" + url.QueryEscape(base64.StdEncoding.EncodeToString(raw)))
	}
	a, b := link(0, 2), link(1, 2)
	rows, e := GoogleBatch("test", [][]byte{b, a})
	if e != nil || len(rows) != 2 {
		t.Fatal(e)
	}
	for _, parts := range [][][]byte{{a}, {a, a}, {a, link(1, 1)}, {a, []byte("invalid")}} {
		if r, e := GoogleBatch("test", parts); e == nil || r != nil {
			t.Fatal("partial")
		}
	}
}
