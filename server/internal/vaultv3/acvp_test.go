package vaultv3

import (
	"bytes"
	"crypto/mlkem"
	"crypto/mlkem/mlkemtest"
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"
)

// Публичный вектор ACVP FIPS 203, группа 3, первый пример из
// CIRCL v1.6.5 kem/mlkem/testdata/ML-KEM-encapDecap-FIPS203.
func TestACVP1024(t *testing.T) {
	b, e := os.ReadFile("testdata/acvp-mlkem1024.json")
	if e != nil {
		t.Fatal(e)
	}
	var v struct{ EK, M, C, K string }
	if e = json.Unmarshal(b, &v); e != nil {
		t.Fatal(e)
	}
	decode := func(s string) []byte {
		raw, e := hex.DecodeString(s)
		if e != nil {
			t.Fatal(e)
		}
		return raw
	}
	pk, e := mlkem.NewEncapsulationKey1024(decode(v.EK))
	if e != nil {
		t.Fatal(e)
	}
	k, c, e := mlkemtest.Encapsulate1024(pk, decode(v.M))
	if e != nil || !bytes.Equal(k, decode(v.K)) || !bytes.Equal(c, decode(v.C)) {
		t.Fatal("ACVP 1024")
	}
}
