package vaultpq

import (
	"bytes"
	"crypto/mlkem"
	"testing"
)

func TestMLKEM1024SerializationRoundTrip(t *testing.T) {
	original, err := mlkem.GenerateKey1024()
	if err != nil {
		t.Fatal(err)
	}
	privateBytes := original.Bytes()
	defer clear(privateBytes)
	publicBytes := original.EncapsulationKey().Bytes()
	private, err := mlkem.NewDecapsulationKey1024(privateBytes)
	if err != nil {
		t.Fatal(err)
	}
	public, err := mlkem.NewEncapsulationKey1024(publicBytes)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(private.EncapsulationKey().Bytes(), public.Bytes()) {
		t.Fatal("decoded keys do not belong to the same key pair")
	}
	sender, ciphertext := public.Encapsulate()
	defer clear(sender)
	receiver, err := private.Decapsulate(ciphertext)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(receiver)
	if !bytes.Equal(sender, receiver) {
		t.Fatal("shared secrets differ")
	}
}
