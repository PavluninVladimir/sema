package vaultv3

import (
	"bytes"
	"crypto/hpke"
	"crypto/mlkem"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"time"

	"github.com/cloudflare/circl/sign/mldsa/mldsa87"
)

const shareMagic = "SVSH\x01"
const prefixSize = len(shareMagic) + 32*4 + 8

// Отпечатки сверяются по независимому каналу. Идентификатор и время
// действия защищены подписью вместе с адресатом, пространством и шифртекстом.
type Transfer struct {
	Sender, Recipient, Space, ID [32]byte
	Until                        int64
}

func (p Transfer) header() []byte {
	b := []byte(shareMagic)
	for _, v := range [][32]byte{p.Sender, p.Recipient, p.Space, p.ID} {
		b = append(b, v[:]...)
	}
	return binary.BigEndian.AppendUint64(b, uint64(p.Until))
}

// Share передаёт только выбранный набор записей, без мастер-пароля и ключей.
func Share(space string, rows []Record, signer *mldsa87.PrivateKey, to hpke.PublicKey, confirm func(Transfer) bool) ([]byte, error) {
	if space == "" || len(rows) == 0 || signer == nil || to == nil || to.KEM().ID() != hpke.MLKEM1024().ID() || confirm == nil {
		return nil, ErrInvalid
	}
	data, e := Pack(rows)
	if e != nil {
		return nil, ErrInvalid
	}
	defer clear(data)
	p := Transfer{Sender: sha256.Sum256(signer.Public().(*mldsa87.PublicKey).Bytes()), Recipient: sha256.Sum256(to.Bytes()), Space: sha256.Sum256([]byte(space)), Until: time.Now().Add(10 * time.Minute).Unix()}
	rand.Read(p.ID[:])
	if !confirm(p) || time.Now().Unix() >= p.Until {
		return nil, ErrInvalid
	}
	h := p.header()
	encrypted, e := hpke.Seal(to, hpke.HKDFSHA512(), hpke.AES256GCM(), h, data)
	if e != nil {
		return nil, ErrInvalid
	}
	packet := append(h, encrypted...)
	sig := make([]byte, mldsa87.SignatureSize)
	if mldsa87.SignTo(signer, packet, []byte(shareMagic), true, sig) != nil {
		return nil, ErrInvalid
	}
	return append(packet, sig...), nil
}

// Receive требует заранее закреплённый ключ отправителя. commit должен
// атомарно сохранить записи и отклонить повтор ID, в том числе после перезапуска.
func Receive(space string, packet []byte, from *mldsa87.PublicKey, recipient hpke.PrivateKey, commit func(Transfer, []byte) error) error {
	if space == "" || from == nil || recipient == nil || recipient.KEM().ID() != hpke.MLKEM1024().ID() || commit == nil || len(packet) <= prefixSize+mldsa87.SignatureSize+mlkem.CiphertextSize1024+16 || len(packet) > prefixSize+mldsa87.SignatureSize+mlkem.CiphertextSize1024+16+MaxPayload {
		return ErrInvalid
	}
	packet = bytes.Clone(packet)
	h := packet[:prefixSize]
	p := Transfer{Sender: sha256.Sum256(from.Bytes()), Recipient: sha256.Sum256(recipient.PublicKey().Bytes()), Space: sha256.Sum256([]byte(space)), Until: int64(binary.BigEndian.Uint64(h[prefixSize-8:]))}
	copy(p.ID[:], h[prefixSize-40:prefixSize-8])
	end := len(packet) - mldsa87.SignatureSize
	if !bytes.Equal(h, p.header()) || p.Until <= time.Now().Unix() || p.Until > time.Now().Add(10*time.Minute).Unix() || !mldsa87.Verify(from, packet[:end], []byte(shareMagic), packet[end:]) {
		return ErrInvalid
	}
	plain, e := hpke.Open(recipient, hpke.HKDFSHA512(), hpke.AES256GCM(), h, packet[prefixSize:end])
	if e != nil {
		return ErrInvalid
	}
	defer clear(plain)
	rows, e := unpack(plain)
	if e != nil || len(rows) == 0 {
		return ErrInvalid
	}
	for _, r := range rows {
		if r.Kind == Authenticator {
			if _, _, err := parseOTP(r.Value); err != nil {
				return ErrInvalid
			}
		}
	}
	if commit(p, plain) != nil {
		return ErrInvalid
	}
	return nil
}
