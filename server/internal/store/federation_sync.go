package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/PavluninVladimir/sema/server/internal/secret"
	"slices"
	"strings"
	"time"
)

type Change struct {
	Origin, Owner, Record, Value      string
	Base, Version, Expires, ChangedAt int64
	Confidence                        int
	Tombstone                         bool
}
type FedCopy struct {
	Peer, Group, Kind, Resource, Record string
	Current                             Change
	Conflict                            *Change
}

func (f *Federation) Subscribe(grant string, until int64) error {
	for _, r := range f.Rules() {
		if r.ID != grant || r.Mode == "deny" || r.Direction != "in" || until <= time.Now().Unix() || until > r.Until {
			continue
		}
		c, ok := f.capability(r.Operation)
		if !ok || c.Effect != "import" || !slices.Equal(c.Fields, r.Fields) {
			return ErrFederation
		}
		if !changed(f.s.db.Exec("INSERT OR REPLACE INTO federation_subscriptions SELECT peer,grp,operation,resource,?,? FROM federation_grants WHERE id=? AND revision=?", encode(r.Fields), until, r.ID, r.Revision)) {
			return ErrFederation
		}
		return nil
	}
	return ErrFederation
}
func (f *Federation) Unsubscribe(id string) error {
	for _, r := range f.Rules() {
		if r.ID == id {
			tx, err := f.s.db.Begin()
			if err != nil {
				return err
			}
			defer tx.Rollback()
			if err = clearFedCache(tx, r); err != nil {
				return err
			}
			return tx.Commit()
		}
	}
	return ErrFederation
}
func (f *Federation) apply(peer string, q Request) error {
	v := q.Change
	now := time.Now().Unix()
	if v == nil || v.Origin != peer || v.Owner != peer || v.Version <= v.Base || v.Base < 0 || v.ChangedAt <= 0 || v.ChangedAt > now+int64(f.Limit("skew")) || v.Expires <= now || len(v.Record) > 128 || !fedName.MatchString(v.Record) || v.Tombstone && v.Value != "" {
		return ErrFederation
	}
	if strings.HasPrefix(q.Operation, "sync.") && v.Value == "" && !v.Tombstone {
		return ErrFederation
	}
	sealed := f.s.seal(encode(v))
	if !secret.Encrypted(sealed) {
		return ErrFederation
	}
	tx, err := f.s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("DELETE FROM federation_versions WHERE expires<=? AND tombstone=0", now); err != nil {
		return err
	}
	var fields string
	var until int64
	err = tx.QueryRow("SELECT fields,expires FROM federation_subscriptions WHERE peer=? AND grp=? AND kind=? AND resource=?", peer, q.Group, q.Operation, q.Resource).Scan(&fields, &until)
	if err != nil || fields != encode(q.Fields) || until < v.Expires {
		return ErrFederation
	}
	var current int64
	var data, conflict string
	var removed bool
	args := []any{peer, q.Group, q.Operation, q.Resource, v.Record}
	where := " WHERE peer=? AND grp=? AND kind=? AND resource=? AND record=?"
	err = tx.QueryRow("SELECT version,data,tombstone,conflict FROM federation_versions"+where, args...).Scan(&current, &data, &removed, &conflict)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if current == v.Version && f.s.open(data) == encode(v) {
		return nil
	}
	if removed || v.Version < current || conflict != "" && !v.Tombstone {
		return ErrFConflict
	}
	if current != v.Base && !v.Tombstone {
		if current == 0 {
			return ErrFConflict
		}
		if _, err = tx.Exec("UPDATE federation_versions SET conflict=?"+where, append([]any{sealed}, args...)...); err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
		if f.Notify != nil {
			f.Notify("Конфликт версий общей записи")
		}
		return ErrFConflict
	}
	if _, err = tx.Exec("INSERT OR REPLACE INTO federation_versions(peer,grp,kind,resource,record,version,data,expires,tombstone) VALUES(?,?,?,?,?,?,?,?,?)", append(args, v.Version, sealed, v.Expires, v.Tombstone)...); err != nil {
		return err
	}
	if err = tx.Commit(); err == nil && q.Operation == "event.notice" && f.Notify != nil {
		f.Notify("Получено событие от связанного Сёмы")
	}
	return err
}
func (f *Federation) Copies() []FedCopy {
	if !f.Enabled() {
		return nil
	}
	now := time.Now().Unix()
	rows, e := f.s.db.Query(`SELECT v.peer,v.grp,v.kind,v.resource,v.record,v.data,v.conflict
 FROM federation_versions v JOIN federation_subscriptions s USING(peer,grp,kind,resource)
 JOIN federation_nodes n ON n.id=v.peer WHERE n.revoked=0 AND s.expires>? AND v.expires>? AND v.tombstone=0 ORDER BY v.version DESC LIMIT 100`, now, now)
	if e != nil {
		return nil
	}
	var list []FedCopy
	for rows.Next() {
		var r FedCopy
		var b, c string
		if rows.Scan(&r.Peer, &r.Group, &r.Kind, &r.Resource, &r.Record, &b, &c) != nil {
			continue
		}
		if json.Unmarshal([]byte(f.s.open(b)), &r.Current) != nil {
			continue
		}
		if c != "" {
			var v Change
			if json.Unmarshal([]byte(f.s.open(c)), &v) == nil && v.Expires > now {
				r.Conflict = &v
			}
		}
		list = append(list, r)
	}
	rows.Close()
	return list
}
func (f *Federation) ResolveCopy(id string, accept bool) error {
	for _, r := range f.Copies() {
		if r.Conflict == nil || r.ID() != id {
			continue
		}
		q := "UPDATE federation_versions SET conflict=''"
		var args []any
		if accept {
			q += ",data=conflict,version=?,expires=?"
			args = []any{r.Conflict.Version, r.Conflict.Expires}
		}
		if !changed(f.s.db.Exec(q+" WHERE peer=? AND grp=? AND kind=? AND resource=? AND record=? AND version=? AND conflict<>''", append(args, r.Peer, r.Group, r.Kind, r.Resource, r.Record, r.Current.Version)...)) {
			return ErrFConflict
		}
		return nil
	}
	return ErrFederation
}
func (r FedCopy) ID() string { return hash([]byte(encode(r))) }
