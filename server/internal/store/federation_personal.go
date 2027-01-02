package store

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"sync"
	"time"
)

// A grant covers one confirmed pairing, never another pairing of the same
// agents. No record payload is kept in the channel table or the audit log.
type PersonalChannel struct {
	Sent, Received int64
	Conflicts      int
}
type personalChannels struct {
	mu       sync.Mutex
	incoming map[string]*personalPart
}
type personalPart struct {
	digest  string
	data    []byte
	updated time.Time
}

const personalMaxBytes = 8 << 20

func (f *Federation) PersonalChannels() []string {
	rows, err := f.s.db.Query("SELECT peer FROM personal_channels ORDER BY sent_at")
	if err != nil {
		return nil
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	return ids
}

func (f *Federation) PersonalChannel(id string) (PersonalChannel, bool) {
	var state PersonalChannel
	err := f.s.db.QueryRow("SELECT sent_at,received_at,conflicts FROM personal_channels WHERE peer=?", id).Scan(&state.Sent, &state.Received, &state.Conflicts)
	return state, err == nil
}

func (f *Federation) SetPersonalChannel(id string, enabled bool) error {
	f.personal.mu.Lock()
	defer f.personal.mu.Unlock()
	delete(f.personal.incoming, id)
	if !enabled {
		_, err := f.s.db.Exec("DELETE FROM personal_channels WHERE peer=?", id)
		return err
	}
	p, err := f.peer(id)
	if err != nil || !p.Active() {
		return ErrFederation
	}
	cert, err := f.agent(p.Agent)
	if err != nil || cert != p.Cert {
		return ErrFederation
	}
	if !changed(f.s.db.Exec(`INSERT INTO personal_channels(peer,binding) SELECT id,token FROM federation_nodes
 WHERE id=? AND local_ok=1 AND remote_ok=1 AND revoked=0 AND token=? ON CONFLICT(peer) DO NOTHING`, id, p.Token)) {
		return ErrFederation
	}
	return nil
}

func (f *Federation) personalAllowed(p FedPeer) (string, error) {
	var received string
	if !p.Active() {
		return "", ErrFederation
	}
	cert, err := f.agent(p.Agent)
	if err != nil || cert != p.Cert {
		return "", ErrFederation
	}
	err = f.s.db.QueryRow(`SELECT c.received FROM personal_channels c JOIN federation_nodes n ON c.peer=n.id AND c.binding=n.token
 WHERE n.id=? AND n.token=? AND n.revoked=0 AND n.local_ok=1 AND n.remote_ok=1`, p.ID, p.Token).Scan(&received)
	if err != nil {
		return "", ErrFederation
	}
	return received, nil
}

// The signed reply acknowledges a digest only after the receiving transaction
// committed. A lost reply is resolved by the next readiness probe.
func (f *Federation) PushPersonal(ctx context.Context, id string) error {
	p, err := f.peer(id)
	if err != nil {
		return err
	}
	if _, err = f.personalAllowed(p); err != nil {
		return err
	}
	if f.Online != nil && !f.Online(p.Agent) {
		return ErrFWait
	}
	ready, err := f.exchange(ctx, p, FedMessage{Operation: "personal.ready"})
	if err != nil || ready.Status != "ready" {
		return ErrFWait
	}
	batch, err := f.s.ExportPersonalSync(ctx, id)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(batch)
	if err != nil {
		return err
	}
	size := (f.Limit("bytes") - 2048) * 3 / 4
	if size < 1 || len(raw) > personalMaxBytes {
		return errors.New("состав превышает лимит синхронизации")
	}
	digest := hash(raw)
	if ready.Result != digest {
		offset := 0
		if ready.ID == digest && ready.Class != "" {
			if json.Unmarshal([]byte(ready.Class), &offset) != nil || offset < 0 || offset >= len(raw) {
				return ErrFederation
			}
		}
		for offset < len(raw) {
			if _, err = f.personalAllowed(p); err != nil {
				return err
			}
			end := min(len(raw), offset+size)
			reply, err := f.exchange(ctx, p, FedMessage{Operation: "personal.part", Group: digest, Status: offset, Token: base64.StdEncoding.EncodeToString(raw[offset:end]), Reply: Reply{Status: encode(len(raw))}})
			if err != nil {
				return err
			}
			if end == len(raw) {
				if reply.Result != digest || reply.Status != "applied" {
					return ErrFederation
				}
			} else if reply.Status != "more" {
				return ErrFederation
			}
			offset = end
		}
	}
	_, err = f.s.db.ExecContext(ctx, "UPDATE personal_channels SET sent_at=unixepoch() WHERE peer=? AND binding=?", p.ID, p.Token)
	return err
}

func (f *Federation) receivePersonal(ctx context.Context, p FedPeer, m FedMessage) (Reply, error) {
	f.personal.mu.Lock()
	defer f.personal.mu.Unlock()
	seen, err := f.personalAllowed(p)
	if err != nil {
		return Reply{}, err
	}
	if f.personal.incoming == nil {
		f.personal.incoming = make(map[string]*personalPart)
	}
	for id, item := range f.personal.incoming {
		if time.Since(item.updated) > 5*time.Minute {
			delete(f.personal.incoming, id)
		}
	}
	part := f.personal.incoming[p.ID]
	if m.Operation == "personal.ready" {
		r := Reply{Status: "ready", Result: seen}
		if part != nil {
			r.ID = part.digest
			r.Class = encode(len(part.data))
		}
		return r, nil
	}
	var total int
	if !validHash(m.Group) || json.Unmarshal([]byte(m.Reply.Status), &total) != nil || total < 1 || total > personalMaxBytes {
		return Reply{}, ErrFederation
	}
	chunk, err := base64.StdEncoding.DecodeString(m.Token)
	if err != nil || len(chunk) == 0 {
		return Reply{}, ErrFederation
	}
	if m.Status == 0 {
		if len(f.personal.incoming) >= 8 && part == nil {
			return Reply{}, ErrFWait
		}
		part = &personalPart{digest: m.Group}
		f.personal.incoming[p.ID] = part
	}
	if part == nil || part.digest != m.Group || len(part.data) != m.Status || len(part.data)+len(chunk) > total {
		return Reply{}, ErrFederation
	}
	part.data = append(part.data, chunk...)
	part.updated = time.Now()
	if len(part.data) < total {
		return Reply{Status: "more"}, nil
	}
	delete(f.personal.incoming, p.ID)
	var batch PersonalSyncBatch
	if hash(part.data) != m.Group || Strict(part.data, &batch, 24) != nil {
		return Reply{}, ErrFederation
	}
	res, err := f.s.ApplyPersonalSync(ctx, p.ID, batch)
	if err != nil {
		return Reply{}, err
	}
	if !changed(f.s.db.ExecContext(ctx, "UPDATE personal_channels SET received=?, received_at=unixepoch(), conflicts=? WHERE peer=? AND binding=?", m.Group, res.Conflicts, p.ID, p.Token)) {
		return Reply{}, ErrFederation
	}
	return Reply{Status: "applied", Result: m.Group}, nil
}
