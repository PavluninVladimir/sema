package vaultv3

import (
	"bytes"
	"encoding/base32"
	"encoding/binary"
	"net/url"
	"strings"
	"time"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"
)

type Kind byte

const (
	Password Kind = iota + 1
	Note
	File
	Authenticator
	RecoveryCode
)

// Record holds synthetic or trusted local input. ID is an opaque reference,
// never a password, account name or file path.
type Record struct {
	ID      string
	Kind    Kind
	Version uint64
	Value   []byte
}

func validID(s string) bool {
	if len(s) == 0 || len(s) > 128 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

// Pack returns a buffer for Create. The caller must clear it after encryption.
func Pack(records []Record) ([]byte, error) {
	size := 4
	seen := map[string]bool{}
	for _, r := range records {
		if !validID(r.ID) || seen[r.ID] || r.Version == 0 || r.Kind < Password || r.Kind > RecoveryCode || len(r.Value) == 0 || len(r.Value) > MaxPayload {
			return nil, ErrInvalid
		}
		if r.Kind == Authenticator {
			if _, _, err := parseOTP(r.Value); err != nil {
				return nil, err
			}
		}
		seen[r.ID] = true
		size += 14 + len(r.ID) + len(r.Value)
		if size > MaxPayload {
			return nil, ErrInvalid
		}
	}
	out := make([]byte, 0, size)
	out = append(out, "REC1"...)
	for _, r := range records {
		out = append(out, byte(r.Kind), byte(len(r.ID)))
		out = binary.BigEndian.AppendUint64(out, r.Version)
		out = binary.BigEndian.AppendUint32(out, uint32(len(r.Value)))
		out = append(out, r.ID...)
		out = append(out, r.Value...)
	}
	return out, nil
}

// Records borrow the session buffer. Reject ambiguous identities and framing.
func unpack(data []byte) (map[string]Record, error) {
	if len(data) > MaxPayload || !bytes.HasPrefix(data, []byte("REC1")) {
		return nil, ErrInvalid
	}
	data = data[4:]
	rows := map[string]Record{}
	for len(data) > 0 {
		if len(data) < 14 {
			return nil, ErrInvalid
		}
		k, n, v, l := Kind(data[0]), int(data[1]), binary.BigEndian.Uint64(data[2:]), binary.BigEndian.Uint32(data[10:])
		data = data[14:]
		if k < Password || k > RecoveryCode || v == 0 || n > len(data) || l == 0 || l > uint32(len(data)-n) {
			return nil, ErrInvalid
		}
		id := string(data[:n])
		if !validID(id) || rows[id].Version != 0 {
			return nil, ErrInvalid
		}
		end := n + int(l)
		rows[id] = Record{id, k, v, data[n:end:end]}
		data = data[end:]
	}
	return rows, nil
}

// Accept a single otpauth TOTP provisioning URI. Reject ambiguous or
// unsupported options rather than silently generating the wrong code.
func parseOTP(raw []byte) (string, totp.ValidateOpts, error) {
	var opts totp.ValidateOpts
	if len(raw) > 4096 {
		return "", opts, ErrInvalid
	}
	u, e := url.Parse(string(raw))
	if e != nil || u.Scheme != "otpauth" || u.Host != "totp" || u.User != nil || u.Fragment != "" || len(u.Path) < 2 {
		return "", opts, ErrInvalid
	}
	q, e := url.ParseQuery(u.RawQuery)
	if e != nil {
		return "", opts, ErrInvalid
	}
	for key, list := range q {
		if len(list) != 1 || list[0] == "" {
			return "", opts, ErrInvalid
		}
		switch key {
		case "secret", "issuer", "digits", "period", "algorithm":
		default:
			return "", opts, ErrInvalid
		}
	}
	switch q.Get("period") {
	case "", "30":
		opts.Period = 30
	case "60":
		opts.Period = 60
	default:
		return "", opts, ErrInvalid
	}
	switch q.Get("digits") {
	case "", "6":
		opts.Digits = otp.DigitsSix
	case "8":
		opts.Digits = otp.DigitsEight
	default:
		return "", opts, ErrInvalid
	}
	switch strings.ToUpper(q.Get("algorithm")) {
	case "", "SHA1":
		opts.Algorithm = otp.AlgorithmSHA1
	case "SHA256":
		opts.Algorithm = otp.AlgorithmSHA256
	case "SHA512":
		opts.Algorithm = otp.AlgorithmSHA512
	default:
		return "", opts, ErrInvalid
	}
	secret := strings.ToUpper(q.Get("secret"))
	decoded, e := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	defer clear(decoded)
	if e != nil || len(decoded) < 10 || base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(decoded) != secret {
		return "", opts, ErrInvalid
	}
	return secret, opts, nil
}

func currentCode(raw []byte, now time.Time) ([]byte, error) {
	secret, opts, e := parseOTP(raw)
	if e != nil || now.Unix() < 0 {
		return nil, ErrInvalid
	}
	code, e := totp.GenerateCodeCustom(secret, now, opts)
	if e != nil {
		return nil, ErrInvalid
	}
	return []byte(code), nil
}
