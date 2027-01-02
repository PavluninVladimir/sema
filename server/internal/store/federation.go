package store

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/nacl/box"
)

var ErrFederation = errors.New("обмен не разрешён")
var ErrFVersion = errors.New("несовместимая версия обмена")
var ErrFConflict = errors.New("конфликт версии или повтор запроса")

const WorkFederation = "federation"
const fedSecret = "federation:identity-v1"

func (s *Store) migrateFederation() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec(`
CREATE TABLE IF NOT EXISTS mail_control (
account TEXT NOT NULL, peer TEXT NOT NULL, binding TEXT NOT NULL, grant_side INTEGER NOT NULL,
identity TEXT NOT NULL, contents TEXT NOT NULL, previous TEXT NOT NULL, cursor TEXT NOT NULL DEFAULT '',
synced TEXT NOT NULL DEFAULT '', PRIMARY KEY(account,peer));
CREATE UNIQUE INDEX IF NOT EXISTS one_mail_loader ON mail_control(account) WHERE grant_side=0;
CREATE TABLE IF NOT EXISTS model_control (id INTEGER PRIMARY KEY CHECK(id=1), state BLOB NOT NULL);
CREATE TABLE IF NOT EXISTS federation_profiles(grp TEXT,peer TEXT,specialty TEXT,preference INTEGER,PRIMARY KEY(grp,peer));
CREATE TABLE IF NOT EXISTS federation_groups (id TEXT PRIMARY KEY, title TEXT NOT NULL, leader TEXT NOT NULL DEFAULT '');
CREATE TABLE IF NOT EXISTS federation_nodes (id TEXT PRIMARY KEY, address TEXT UNIQUE NOT NULL, public TEXT UNIQUE NOT NULL, agent TEXT NOT NULL, cert TEXT NOT NULL, local_ok INTEGER DEFAULT 0, remote_ok INTEGER DEFAULT 0, revoked INTEGER DEFAULT 0, seen TEXT DEFAULT '', token TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS federation_profile_access(peer TEXT PRIMARY KEY REFERENCES federation_nodes(id) ON DELETE CASCADE, binding TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS federation_profile_memory(peer TEXT NOT NULL, area TEXT NOT NULL, binding TEXT NOT NULL, revision TEXT NOT NULL, PRIMARY KEY(peer,area));
CREATE TRIGGER IF NOT EXISTS federation_profile_memory_revoke AFTER DELETE ON federation_profile_access
  BEGIN DELETE FROM federation_profile_memory WHERE peer=OLD.peer; END;
CREATE TRIGGER IF NOT EXISTS federation_profile_memory_rebind AFTER UPDATE OF binding ON federation_profile_access
  WHEN NEW.binding<>OLD.binding BEGIN DELETE FROM federation_profile_memory WHERE peer=OLD.peer; END;
CREATE TABLE IF NOT EXISTS federation_full_profile(id INTEGER PRIMARY KEY CHECK(id=1), peer TEXT NOT NULL, binding TEXT NOT NULL, grant_token TEXT NOT NULL, returned_token TEXT NOT NULL DEFAULT '', returning_token TEXT NOT NULL DEFAULT '', returning_digest TEXT NOT NULL DEFAULT '', returning_code TEXT NOT NULL DEFAULT '', returning_expected TEXT NOT NULL DEFAULT '', source_workspace TEXT NOT NULL DEFAULT '', source_node TEXT NOT NULL DEFAULT '', target_workspace TEXT NOT NULL DEFAULT '', active_copy INTEGER NOT NULL DEFAULT 0, ui_requires_regrant INTEGER NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS personal_channels(peer TEXT PRIMARY KEY REFERENCES federation_nodes(id) ON DELETE CASCADE,
 binding TEXT NOT NULL, received TEXT NOT NULL DEFAULT '', sent_at INTEGER NOT NULL DEFAULT 0, received_at INTEGER NOT NULL DEFAULT 0, conflicts INTEGER NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS federation_invitations (digest TEXT PRIMARY KEY, agent TEXT NOT NULL, cert TEXT NOT NULL, grp TEXT NOT NULL, until_at INTEGER NOT NULL, claimed TEXT DEFAULT '', revoked INTEGER DEFAULT 0);
CREATE TABLE IF NOT EXISTS federation_memberships (grp TEXT, peer TEXT, role TEXT NOT NULL, PRIMARY KEY(grp,peer));
CREATE TABLE IF NOT EXISTS federation_grants (id TEXT PRIMARY KEY, grp TEXT, peer TEXT, direction TEXT, operation TEXT, resource TEXT, mode TEXT, rule TEXT, revision TEXT, remaining INTEGER, balance INTEGER, UNIQUE(grp,peer,direction,operation,resource));
CREATE TABLE IF NOT EXISTS federation_attempts (sender TEXT, id TEXT, expires INTEGER, stamp INTEGER, PRIMARY KEY(sender,id));
CREATE INDEX IF NOT EXISTS federation_attempt_time ON federation_attempts(expires);
CREATE TABLE IF NOT EXISTS federation_reservations (key TEXT PRIMARY KEY, generation INTEGER NOT NULL, digest TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS federation_retries (id TEXT PRIMARY KEY, failures INTEGER);
CREATE TABLE IF NOT EXISTS federation_requests (id TEXT PRIMARY KEY, corr TEXT, peer TEXT, grp TEXT, direction TEXT, operation TEXT, digest TEXT, grant_id TEXT, revision TEXT, status TEXT, deadline INTEGER, cost INTEGER, body TEXT, result TEXT DEFAULT '', stamp INTEGER);
CREATE INDEX IF NOT EXISTS federation_agenda_correlation ON federation_requests(direction, peer, grp, corr) WHERE operation='calendar.reserve';
CREATE TABLE IF NOT EXISTS federation_subscriptions (peer TEXT, grp TEXT, kind TEXT, resource TEXT, fields TEXT, expires INTEGER, PRIMARY KEY(peer,grp,kind,resource));
CREATE TABLE IF NOT EXISTS federation_versions (peer TEXT, grp TEXT, kind TEXT, resource TEXT, record TEXT, version INTEGER, data TEXT, expires INTEGER, tombstone INTEGER, conflict TEXT DEFAULT '', PRIMARY KEY(peer,grp,kind,resource,record));
CREATE TABLE IF NOT EXISTS federation_audit (id INTEGER PRIMARY KEY, stamp INTEGER, peer TEXT, grp TEXT, corr TEXT, operation TEXT, status TEXT, cost INTEGER, bytes INTEGER, delay INTEGER);
CREATE TABLE IF NOT EXISTS federation_limits (name TEXT PRIMARY KEY, value INTEGER);
INSERT OR IGNORE INTO federation_limits VALUES ('bytes',65536),('rate',120),('depth',12),('parallel',8),('attempts',4),('branches',4),('budget',10000),('seconds',60),('skew',10),('retention',86400);
`)
	if err != nil {
		return err
	}
	if _, err = tx.Exec(profileMemoryReplicaSchema); err != nil {
		return err
	}
	var profileBucket bool
	if err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_info('federation_attempts') WHERE name='profile')").Scan(&profileBucket); err != nil {
		return err
	}
	if !profileBucket {
		if _, err = tx.Exec("ALTER TABLE federation_attempts ADD COLUMN profile INTEGER NOT NULL DEFAULT 0"); err != nil {
			return err
		}
	}
	if _, err = tx.Exec("CREATE INDEX IF NOT EXISTS federation_attempt_rate ON federation_attempts(profile,stamp)"); err != nil {
		return err
	}
	return tx.Commit()
}

type Federation struct {
	s            *Store
	Enabled      func() bool
	Relay        func(context.Context, string, Packet) (Packet, error)
	Notify       func(string)
	Online       func(string) bool
	Safe         func(string) bool
	Model        func(context.Context, string, string) (string, error)
	Models       func(string) bool
	Extra        func() []Capability
	mu           sync.Mutex
	live         map[string]map[string]context.CancelFunc
	personal     personalChannels
	modelHandler func(context.Context, string, string, []byte) ([]byte, error)
}

func (s *Store) NewFederation() *Federation {
	return &Federation{s: s, live: map[string]map[string]context.CancelFunc{}}
}

type FedNode struct{ ID, Address, Key, Box string }
type identity struct {
	Node    FedNode
	Sign    ed25519.PrivateKey
	Private [32]byte
}
type FedInvite struct {
	V                 int
	Node              FedNode
	Group, Token, Pin string
	Expires           int64
}
type FedPeer struct {
	FedNode
	Agent, Cert, Token, Seen string
	Local, Remote, Revoked   bool
}

func (p FedPeer) Active() bool { return p.Local && p.Remote && !p.Revoked }
func hash(b []byte) string     { return fmt.Sprintf("%x", sha256.Sum256(b)) }
func encode(v any) string      { b, _ := json.Marshal(v); return string(b) }
func validID(s string) bool {
	v, e := uuid.Parse(s)
	return e == nil && v != uuid.Nil && v.String() == s
}
func validHash(s string) bool {
	_, err := hex.DecodeString(s)
	return len(s) == 64 && err == nil && s == strings.ToLower(s)
}
func (n FedNode) valid() bool {
	return validID(n.ID) && validHash(n.Address) && validHash(n.Key) && validHash(n.Box)
}
func (n FedNode) Fingerprint() string {
	k, _ := hex.DecodeString(n.Key)
	der, _ := x509.MarshalPKIXPublicKey(ed25519.PublicKey(k))
	return hash(der)
}
func (f *Federation) private() (identity, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var k identity
	if f.Enabled == nil || !f.Enabled() || !f.s.SecretsEncrypted() {
		return k, ErrFederation
	}
	if _, ok := f.s.Secret(fedSecret); ok {
		raw, ok := f.s.SecretValue(fedSecret)
		if !ok || json.Unmarshal([]byte(raw), &k) != nil || len(k.Sign) != ed25519.PrivateKeySize || !k.Node.valid() {
			return identity{}, ErrFederation
		}
		return k, nil
	}
	root, ok := f.s.SecretValue("agents:root-cert")
	if !ok || root == "" {
		return k, ErrFederation
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return k, err
	}
	pk, sk, err := box.GenerateKey(rand.Reader)
	if err != nil {
		return k, err
	}
	k = identity{FedNode{uuid.NewString(), hash([]byte(root)), hex.EncodeToString(pub), hex.EncodeToString(pk[:])}, priv, *sk}
	err = f.s.SaveSecret(&Secret{Name: fedSecret, Kind: SecretOther, Note: "Удостоверение обмена Сёмы"}, encode(k))
	return k, err
}
func (f *Federation) Identity() (FedNode, error) { k, err := f.private(); return k.Node, err }

func (f *Federation) agent(name string) (string, error) {
	a, ok := f.s.Agent(name)
	if !ok || a.State != AgentOK || (a.Role != "" && a.Role != "житель") || a.Fingerprint == "" || !f.Enabled() {
		return "", ErrFederation
	}
	for _, c := range a.Allowed {
		if c == "обмен" {
			return a.Fingerprint, nil
		}
	}
	return "", ErrFederation
}
func (f *Federation) NewGroup(title string) (string, error) {
	title = strings.TrimSpace(title)
	if !f.Enabled() || title == "" || len(title) > 128 {
		return "", ErrFederation
	}
	id := uuid.NewString()
	_, err := f.s.db.Exec("INSERT INTO federation_groups(id,title) VALUES(?,?)", id, title)
	return id, err
}
func (f *Federation) Invite(agent, group string, lifetime time.Duration) (string, error) {
	cert, err := f.agent(agent)
	if err != nil {
		return "", err
	}
	n, err := f.Identity()
	if err != nil {
		return "", err
	}
	if !validID(group) || lifetime <= 0 || lifetime > time.Hour {
		return "", ErrFederation
	}
	tok := make([]byte, 32)
	rand.Read(tok)
	v := FedInvite{1, n, group, hex.EncodeToString(tok), n.Fingerprint(), time.Now().Add(lifetime).Unix()}
	r, err := f.s.db.Exec("INSERT INTO federation_invitations(digest,agent,cert,grp,until_at) SELECT ?,?,?,id,? FROM federation_groups WHERE id=?", hash(tok), agent, cert, v.Expires, group)
	if !changed(r, err) {
		return "", ErrFederation
	}
	return base64.RawURLEncoding.EncodeToString([]byte(encode(v))), nil
}
func changed(r sql.Result, err error) bool {
	if err != nil {
		return false
	}
	n, e := r.RowsAffected()
	return e == nil && n == 1
}
func (f *Federation) RevokeInvite(id string) error {
	if !changed(f.s.db.Exec("UPDATE federation_invitations SET revoked=1 WHERE digest=? AND claimed='' AND revoked=0", id)) {
		return ErrFederation
	}
	return nil
}
func (f *Federation) peer(id string) (FedPeer, error) {
	var p FedPeer
	var pub string
	err := f.s.db.QueryRow("SELECT public,agent,cert,token,seen,local_ok,remote_ok,revoked FROM federation_nodes WHERE id=?", id).Scan(&pub, &p.Agent, &p.Cert, &p.Token, &p.Seen, &p.Local, &p.Remote, &p.Revoked)
	if err != nil || json.Unmarshal([]byte(pub), &p.FedNode) != nil || p.ID != id {
		return FedPeer{}, ErrFederation
	}
	return p, nil
}
func (f *Federation) bind(agent, cert, group string, n FedNode, token string, issuer bool) error {
	local, err := f.Identity()
	if err != nil || !n.valid() || n.Address == local.Address || n.ID == local.ID || !validID(group) || !validHash(token) {
		return ErrFederation
	}
	b, _ := hex.DecodeString(token)
	digest := hash(b)
	tx, err := f.s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if issuer {
		if !changed(tx.Exec("UPDATE federation_invitations SET claimed=? WHERE digest=? AND agent=? AND cert=? AND grp=? AND claimed='' AND revoked=0 AND until_at>?", n.ID, digest, agent, cert, group, time.Now().Unix())) {
			return ErrFederation
		}
	} else if _, err = tx.Exec("INSERT OR IGNORE INTO federation_groups(id,title) VALUES(?,?)", group, "Группа "+group[:8]); err != nil {
		return err
	}
	if _, err = tx.Exec("DELETE FROM federation_nodes WHERE address=? AND revoked=1", n.Address); err != nil {
		return err
	}
	if !changed(tx.Exec("INSERT INTO federation_nodes(id,address,public,agent,cert,token) VALUES(?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET address=excluded.address,public=excluded.public,agent=excluded.agent,cert=excluded.cert,token=excluded.token,revoked=0,local_ok=0,remote_ok=0 WHERE revoked=1", n.ID, n.Address, encode(n), agent, cert, digest)) {
		return ErrFederation
	}
	if _, err = tx.Exec("INSERT INTO federation_memberships(grp,peer,role) VALUES(?,?,'member')", group, n.ID); err != nil {
		return ErrFederation
	}
	return tx.Commit()
}

func (f *Federation) Join(ctx context.Context, agent, code string) (string, error) {
	if len(code) > 4096 {
		return "", ErrFederation
	}
	raw, err := base64.RawURLEncoding.DecodeString(code)
	var v FedInvite
	if err != nil || Strict(raw, &v, 8) != nil || v.V != 1 || !v.Node.valid() || !validHash(v.Token) || !validID(v.Group) || v.Node.Fingerprint() != v.Pin || v.Expires <= time.Now().Unix() {
		return "", ErrFederation
	}
	cert, err := f.agent(agent)
	if err != nil {
		return "", err
	}
	_, err = f.exchange(ctx, FedPeer{FedNode: v.Node, Agent: agent, Cert: cert}, FedMessage{Operation: "pair.claim", Group: v.Group, Token: v.Token})
	if err != nil {
		return "", err
	}
	return v.Node.ID, f.bind(agent, cert, v.Group, v.Node, v.Token, false)
}
func (f *Federation) Confirm(ctx context.Context, peer, pin string) error {
	p, e := f.peer(peer)
	if e != nil || p.Revoked || p.Fingerprint() != pin {
		return ErrFederation
	}
	if !changed(f.s.db.Exec("UPDATE federation_nodes SET local_ok=1 WHERE id=? AND token=? AND revoked=0", peer, p.Token)) {
		return ErrFederation
	}
	_, err := f.exchange(ctx, p, FedMessage{Operation: "pair.confirm", Token: p.Token})
	return err
}
func (f *Federation) Revoke(peer string) error {
	tx, err := f.s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if !changed(tx.Exec("UPDATE federation_nodes SET revoked=1,local_ok=0,remote_ok=0 WHERE id=?", peer)) {
		return ErrFederation
	}
	for _, q := range []string{"DELETE FROM federation_profile_access WHERE peer=?", "UPDATE federation_full_profile SET grant_token='' WHERE peer=?", "DELETE FROM personal_channels WHERE peer=?", "DELETE FROM federation_grants WHERE peer=?", "DELETE FROM federation_memberships WHERE peer=?", "UPDATE federation_groups SET leader='' WHERE leader=?", "DELETE FROM federation_versions WHERE peer=?", "DELETE FROM federation_subscriptions WHERE peer=?", "UPDATE federation_requests SET body='',result='',status=CASE WHEN status='running' THEN 'reconciliation_required' ELSE 'revoked' END WHERE peer=?"} {
		if _, err = tx.Exec(q, peer); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err == nil {
		f.stop(peer)
	}
	return err
}
func (f *Federation) stop(peer string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for id, group := range f.live {
		if peer == "" || peer == id {
			for _, cancel := range group {
				cancel()
			}
		}
	}
}
func (f *Federation) Rotate() error {
	peers, err := f.Peers()
	if err != nil {
		return err
	}
	for _, p := range peers {
		if err = f.Revoke(p.ID); err != nil {
			return err
		}
	}
	if _, err = f.s.db.Exec("UPDATE federation_invitations SET revoked=1"); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if err = f.s.DeleteSecret(fedSecret); err != nil {
		return err
	}
	_, err = f.s.db.Exec("DELETE FROM federation_nodes WHERE revoked=1")
	return err
}

func (f *Federation) Stop()         { f.stop("") }
func (f *Federation) AuditRefusal() { f.log(Request{Operation: "ui"}, "", "denied", 0, time.Now()) }
