package vaultv3

import (
	"encoding/base32"
	"encoding/base64"
	"fmt"
	"google.golang.org/protobuf/encoding/protowire"
	"net/url"
	"unicode/utf8"
)

// Разбираем только известные поля и ограничиваем размер до декодирования.
type fields struct {
	nums  [8]uint64
	parts [8][][]byte
}

func parseFields(b []byte, outer bool) (fields, error) {
	var f fields
	var seen [8]bool
	for len(b) > 0 {
		n, typ, l := protowire.ConsumeTag(b)
		if l < 0 || n < 1 || n > 7 || outer && n > 5 || seen[n] && !(outer && n == 1) {
			return fields{}, ErrInvalid
		}
		b = b[l:]
		seen[n] = true
		if n == 1 || !outer && n <= 3 {
			if typ != protowire.BytesType || len(f.parts[n]) >= 100 {
				return fields{}, ErrInvalid
			}
			v, l := protowire.ConsumeBytes(b)
			if l < 0 {
				return fields{}, ErrInvalid
			}
			b = b[l:]
			f.parts[n] = append(f.parts[n], v)
		} else {
			if typ != protowire.VarintType {
				return fields{}, ErrInvalid
			}
			v, l := protowire.ConsumeVarint(b)
			if l < 0 {
				return fields{}, ErrInvalid
			}
			b = b[l:]
			f.nums[n] = v
		}
	}
	return f, nil
}
func googleRow(b []byte, id string) (Record, error) {
	f, e := parseFields(b, false)
	if e != nil || len(f.parts[1]) != 1 || len(f.parts[2]) != 1 || !utf8.Valid(f.parts[2][0]) || len(f.parts[2][0]) == 0 || f.nums[6] != 2 || f.nums[7] != 0 || f.nums[4] < 1 || f.nums[4] > 3 || f.nums[5] < 1 || f.nums[5] > 2 {
		return Record{}, ErrInvalid
	}
	q := url.Values{}
	q.Set("secret", base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(f.parts[1][0]))
	q.Set("algorithm", []string{"", "SHA1", "SHA256", "SHA512"}[f.nums[4]])
	q.Set("digits", []string{"", "6", "8"}[f.nums[5]])
	if len(f.parts[3]) > 0 && len(f.parts[3][0]) > 0 {
		if !utf8.Valid(f.parts[3][0]) {
			return Record{}, ErrInvalid
		}
		q.Set("issuer", string(f.parts[3][0]))
	}
	raw := []byte("otpauth://totp/" + url.PathEscape(string(f.parts[2][0])) + "?" + q.Encode())
	if _, _, e = parseOTP(raw); e != nil {
		clear(raw)
		return Record{}, ErrInvalid
	}
	return Record{id, Authenticator, 1, raw}, nil
}

// GoogleBatch проверяет комплект целиком. Частичные пакеты, HOTP,
// повторяющиеся части и неизвестные версии не попадают в архив.
func GoogleBatch(prefix string, links [][]byte) ([]Record, error) {
	if !validID(prefix) || len(prefix) > 100 || len(links) == 0 || len(links) > 32 {
		return nil, ErrInvalid
	}
	var batch uint64
	seen := map[uint64]bool{}
	var rows []Record
	ok := false
	defer func() {
		if !ok {
			for _, r := range rows {
				clear(r.Value)
			}
		}
	}()
	for i, link := range links {
		if len(link) > 16384 {
			return nil, ErrInvalid
		}
		u, e := url.Parse(string(link))
		if e != nil || u.Scheme != "otpauth-migration" || u.Host != "offline" || u.Path != "" || u.User != nil || u.Fragment != "" {
			return nil, ErrInvalid
		}
		q, e := url.ParseQuery(u.RawQuery)
		if e != nil || len(q) != 1 || len(q["data"]) != 1 {
			return nil, ErrInvalid
		}
		raw, e := base64.StdEncoding.Strict().DecodeString(q.Get("data"))
		defer clear(raw)
		if e != nil {
			return nil, ErrInvalid
		}
		f, e := parseFields(raw, true)
		idx := f.nums[4]
		if e != nil || len(f.parts[1]) == 0 || f.nums[2] != 1 || f.nums[3] != uint64(len(links)) || idx >= f.nums[3] || seen[idx] || i > 0 && batch != f.nums[5] {
			return nil, ErrInvalid
		}
		batch = f.nums[5]
		seen[idx] = true
		for j, part := range f.parts[1] {
			row, e := googleRow(part, fmt.Sprintf("%s_%d_%d", prefix, idx, j))
			if e != nil {
				return nil, e
			}
			rows = append(rows, row)
		}
	}
	ok = true
	return rows, nil
}
