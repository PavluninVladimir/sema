// Package vaultv3 implements the local encrypted snapshot format. The caller
// keeps the current Anchor outside attacker-controlled snapshot storage.
package vaultv3

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"

	"github.com/tink-crypto/tink-go/v2/aead/subtle"
	"golang.org/x/crypto/argon2"
)

const (
	// Version 3, suite 1 fixes both the AEAD and the Argon2id profile.
	magic      = "SVLT\x03\x01"
	saltOffset = len(magic) + 32 + 8
	headerSize = saltOffset + 16
	overhead   = 12 + 16
	slot       = 32 + overhead
	dataOffset = headerSize + 2*slot
	MaxPayload = 16 << 20
)

var ErrInvalid = errors.New("vault unavailable or invalid")

// Anchor must come from trusted state. Never derive it from a supplied backup.
type Anchor struct {
	Revision uint64
	Digest   [32]byte
}

func derive(password, salt []byte) []byte {
	return argon2.IDKey(password, salt, 3, 64*1024, 4, 32)
}

func header(space string, rev uint64) []byte {
	h := sha256.Sum256([]byte(space))
	return binary.BigEndian.AppendUint64(append([]byte(magic), h[:]...), rev)
}

// Create returns the recovery key separately, exactly once. The caller owns
// and must clear password, recovery key and plaintext buffers.
func Create(space string, password, data []byte) ([]byte, Anchor, []byte, error) {
	return seal(space, 1, password, data)
}

func seal(space string, rev uint64, password, data []byte) ([]byte, Anchor, []byte, error) {
	if space == "" || rev == 0 || len(password) == 0 || len(data) > MaxPayload {
		return nil, Anchor{}, nil, ErrInvalid
	}
	h := append(header(space, rev), make([]byte, 16)...)
	rand.Read(h[saltOffset:])
	dek := make([]byte, 32)
	defer clear(dek)
	rand.Read(dek)
	kek := derive(password, h[saltOffset:])
	defer clear(kek)
	recovery := make([]byte, 32)
	rand.Read(recovery)
	out := bytes.Clone(h)
	for i, key := range [][]byte{kek, recovery, dek} {
		a, err := subtle.NewAESGCMSIV(key)
		if err != nil {
			clear(recovery)
			return nil, Anchor{}, nil, ErrInvalid
		}
		plain := dek
		aad := append(bytes.Clone(h), byte(i))
		if i == 2 {
			plain = data
			aad = append(aad, out[headerSize:]...)
		}
		enc, err := a.Encrypt(plain, aad)
		if err != nil {
			clear(recovery)
			return nil, Anchor{}, nil, ErrInvalid
		}
		out = append(out, enc...)
	}
	return out, Anchor{rev, sha256.Sum256(out)}, recovery, nil
}

// Open never tries the recovery slot as a fallback.
func Open(space string, anchor Anchor, blob, password []byte) ([]byte, error) {
	return open(space, anchor, blob, password, false)
}

func open(space string, anchor Anchor, blob, key []byte, recovering bool) ([]byte, error) {
	if space == "" || anchor.Revision == 0 || len(key) == 0 || len(blob) < dataOffset+overhead || len(blob) > dataOffset+overhead+MaxPayload ||
		!bytes.Equal(blob[:saltOffset], header(space, anchor.Revision)) || sha256.Sum256(blob) != anchor.Digest {
		return nil, ErrInvalid
	}
	h := blob[:headerSize]
	index := 0
	if recovering {
		if len(key) != 32 {
			return nil, ErrInvalid
		}
		index = 1
	} else {
		key = derive(key, h[saltOffset:])
		defer clear(key)
	}
	a, err := subtle.NewAESGCMSIV(key)
	if err != nil {
		return nil, ErrInvalid
	}
	start := headerSize + index*slot
	dek, err := a.Decrypt(blob[start:start+slot], append(bytes.Clone(h), byte(index)))
	defer clear(dek)
	if err != nil || len(dek) != 32 {
		return nil, ErrInvalid
	}
	payload, err := subtle.NewAESGCMSIV(dek)
	if err != nil {
		return nil, ErrInvalid
	}
	data, err := payload.Decrypt(blob[dataOffset:], append(append(bytes.Clone(h), 2), blob[headerSize:dataOffset]...))
	if err != nil {
		clear(data)
		return nil, ErrInvalid
	}
	return data, nil
}

// Rotate re-encrypts the complete snapshot with fresh keys. The caller must
// persist the replacement recovery key before committing the new anchor.
func Rotate(space string, anchor Anchor, blob, oldPassword, newPassword []byte) ([]byte, Anchor, []byte, error) {
	return replace(space, anchor, blob, oldPassword, newPassword, false)
}

// Recover requires the independent 32-byte recovery key and rotates both slots.
func Recover(space string, anchor Anchor, blob, recovery, newPassword []byte) ([]byte, Anchor, []byte, error) {
	return replace(space, anchor, blob, recovery, newPassword, true)
}

func replace(space string, anchor Anchor, blob, key, password []byte, recovering bool) ([]byte, Anchor, []byte, error) {
	data, err := open(space, anchor, blob, key, recovering)
	if err != nil {
		return nil, Anchor{}, nil, err
	}
	defer clear(data)
	return seal(space, anchor.Revision+1, password, data)
}
