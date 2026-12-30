package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
)

// CoreItem is a search projection, never an authority for executing actions.
// Source and scope are checked before returning any result.
type CoreItem struct {
	ID, Revision                    int64
	Source, Scope, Ref, Title, Body string
}

type coreSource struct{ table, source, ref, scope, title, body, visible string }

var coreSources = []coreSource{
	{"messages", "mail", "trim(m.message_id,' <>')", "m.account", "m.subject||' '||m.from_name||' '||m.from_addr",
		"coalesce(nullif((SELECT text FROM message_bodies WHERE message_id=m.id),''),m.snippet)", "trim(m.message_id,' <>')<>''"},
	{"attachments", "files", "m.id", "coalesce((SELECT account FROM messages WHERE id=m.message_id),'')", "m.filename", "m.summary||' '||m.extracted", "1"},
	{"wiki_pages", "wiki", "m.id", "''", "m.title", "m.body", "1"},
	{"personal_tasks", "personal", "m.id", "''", "m.title", "m.due||CASE WHEN m.done THEN ' выполнено' ELSE '' END", "1"},
	{"personal_projects", "projects", "m.id", "''", "m.name", "''", "1"},
	{"chat_msgs", "chat", "m.id", "m.chat_id", "m.role", "m.content", "m.role IN ('user','assistant')"},
	{"calendar_events", "calendar", "m.id", "m.calendar",
		"json_extract(cast(m.content AS TEXT),'$.Title')",
		"m.start_at||' '||m.end_at||' '||coalesce(json_extract(cast(m.content AS TEXT),'$.Place'),'')||' '||coalesce(json_extract(cast(m.content AS TEXT),'$.Notes'),'')",
		"m.visible=1 AND json_valid(cast(m.content AS TEXT))"},
}

const coreInsert = "INSERT INTO core_items(source,scope,ref,title,body) "
const coreConflict = ` ON CONFLICT(source,scope,ref) DO UPDATE SET title=excluded.title,body=excluded.body,
 expires=0,revision=core_items.revision+1, model='', vector=NULL
 WHERE core_items.title<>excluded.title OR core_items.body<>excluded.body`

func (c coreSource) project(where string) string {
	return coreInsert + fmt.Sprintf("SELECT '%s',cast(%s AS TEXT),cast(%s AS TEXT),substr(coalesce(%s,''),1,1000),substr(coalesce(%s,''),1,32000) FROM %s m WHERE (%s) AND (%s)", c.source, c.scope, c.ref, c.title, c.body, c.table, c.visible, where) + coreConflict
}

// Triggers run in the source transaction, including rollbacks and cascades.
// Only the fixed expressions above are interpolated, never input data.
func (s *Store) migrateCoreIndex() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec(`
CREATE TABLE IF NOT EXISTS desk_offline (
 account TEXT NOT NULL, object TEXT NOT NULL, expires INTEGER NOT NULL, payload TEXT NOT NULL,
 PRIMARY KEY(account,object));
CREATE INDEX IF NOT EXISTS desk_offline_expiry ON desk_offline(expires);
CREATE TABLE IF NOT EXISTS desk_meetings (
 account TEXT NOT NULL,start INTEGER NOT NULL,expires INTEGER NOT NULL,payload TEXT NOT NULL,
 PRIMARY KEY(account,start));
CREATE TABLE IF NOT EXISTS core_items (
 id INTEGER PRIMARY KEY AUTOINCREMENT,source TEXT NOT NULL,scope TEXT NOT NULL,ref TEXT NOT NULL,
 title TEXT NOT NULL, body TEXT NOT NULL, revision INTEGER NOT NULL DEFAULT 1,
 model TEXT NOT NULL DEFAULT '',vector BLOB,expires INTEGER NOT NULL DEFAULT 0,
 UNIQUE(source,scope,ref));
CREATE INDEX IF NOT EXISTS core_pending ON core_items(model,id);
CREATE INDEX IF NOT EXISTS core_expiry ON core_items(expires) WHERE expires>0;
CREATE VIRTUAL TABLE IF NOT EXISTS core_fts USING fts5(title,body,content='core_items',content_rowid='id',tokenize='unicode61 remove_diacritics 2');
CREATE TRIGGER IF NOT EXISTS core_ai AFTER INSERT ON core_items BEGIN
 INSERT INTO core_fts(rowid,title,body) VALUES(new.id,new.title,new.body); END;
CREATE TRIGGER IF NOT EXISTS core_ad AFTER DELETE ON core_items BEGIN
 INSERT INTO core_fts(core_fts,rowid,title,body) VALUES('delete',old.id,old.title,old.body); END;
CREATE TRIGGER IF NOT EXISTS core_au AFTER UPDATE OF title,body ON core_items WHEN old.title<>new.title OR old.body<>new.body BEGIN
 INSERT INTO core_fts(core_fts,rowid,title,body) VALUES('delete',old.id,old.title,old.body);
 INSERT INTO core_fts(rowid,title,body) VALUES(new.id,new.title,new.body); END;
CREATE TABLE IF NOT EXISTS core_progress (name TEXT PRIMARY KEY,after_row INTEGER NOT NULL DEFAULT 0,until_row INTEGER NOT NULL);`)
	if err != nil {
		return err
	}
	for _, c := range coreSources {
		// Existing data is backfilled in bounded pages after startup.
		_, err = tx.Exec("INSERT OR IGNORE INTO core_progress(name,until_row) SELECT ?,coalesce(max(rowid),0) FROM "+c.table, c.table)
		if err != nil {
			return err
		}
		old := func(v string) string { return strings.ReplaceAll(v, "m.", "old.") }
		drop := fmt.Sprintf("DELETE FROM core_items WHERE source='%s' AND scope=cast(%s AS TEXT) AND ref=cast(%s AS TEXT)", c.source, old(c.scope), old(c.ref))
		changed := strings.ReplaceAll(c.ref, "m.", "new.") + " IS NOT " + old(c.ref) + " OR " + strings.ReplaceAll(c.scope, "m.", "new.") + " IS NOT " + old(c.scope) + " OR NOT (" + strings.ReplaceAll(c.visible, "m.", "new.") + ")"
		if c.table == "attachments" {
			// A parent message may already be gone by the time its file is removed.
			drop = "DELETE FROM core_items WHERE source='files' AND ref=cast(old.id AS TEXT)"
		}
		up := c.project("m.rowid=new.rowid")
		if c.table == "messages" {
			up += "; UPDATE core_items SET expires=0 WHERE source='mail' AND scope=new.account AND ref=trim(new.message_id,' <>') AND expires>0"
		}
		for _, tr := range []struct{ event, sql string }{{"INSERT", up}, {"DELETE", drop}, {"UPDATE", drop + " AND (" + changed + "); " + up}} {
			if _, err = tx.Exec("CREATE TRIGGER IF NOT EXISTS core_" + c.table + "_" + tr.event + " AFTER " + tr.event + " ON " + c.table + " BEGIN " + tr.sql + "; END"); err != nil {
				return fmt.Errorf("%s %s: %w", c.table, tr.event, err)
			}
		}
	}
	for _, event := range []string{"INSERT", "UPDATE", "DELETE"} {
		id := "new.message_id"
		if event == "DELETE" {
			id = "old.message_id"
		}
		if _, err = tx.Exec("CREATE TRIGGER IF NOT EXISTS core_body_" + event + " AFTER " + event + " ON message_bodies BEGIN " + coreSources[0].project("m.id="+id) + "; END"); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) BackfillCore(ctx context.Context) (bool, error) {
	var table string
	var after, until int64
	err := s.db.QueryRowContext(ctx, "SELECT name,after_row,until_row FROM core_progress WHERE until_row>after_row LIMIT 1").Scan(&table, &after, &until)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, c := range coreSources {
		if table != c.table {
			continue
		}
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return false, err
		}
		defer tx.Rollback()
		var end int64
		err = tx.QueryRowContext(ctx, "SELECT coalesce(max(rowid),?) FROM (SELECT rowid FROM "+table+" WHERE rowid>? AND rowid<=? ORDER BY rowid LIMIT 100)", until, after, until).Scan(&end)
		if err != nil {
			return false, err
		}
		if _, err = tx.ExecContext(ctx, c.project("m.rowid>? AND m.rowid<=?"), after, end); err != nil {
			return false, err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE core_progress SET after_row=? WHERE name=?", end, table); err != nil {
			return false, err
		}
		return true, tx.Commit()
	}
	return false, fmt.Errorf("unknown core source")
}

// Cache projections for live messages do not start classification, moves or
// notifications. A saved body takes precedence over a later envelope refresh.
func (s *Store) IndexLiveMail(account string, rows []CoreItem, ttl time.Duration) error {
	if len(rows) == 0 || ttl <= 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	expires := time.Now().Add(ttl).Unix()
	stmt, err := tx.Prepare(`INSERT INTO core_items(source,scope,ref,title,body,expires)
   SELECT 'mail',?,?,substr(?,1,1000),substr(?,1,32000),? WHERE NOT EXISTS
    (SELECT 1 FROM core_items WHERE source='mail' AND scope=? AND ref=? AND expires=0)
   ON CONFLICT(source,scope,ref) DO UPDATE SET expires=excluded.expires,
   title=excluded.title,body=coalesce(nullif(excluded.body,''),core_items.body),
   revision=revision+1,model='',vector=NULL WHERE core_items.title<>excluded.title OR (excluded.body<>'' AND core_items.body<>excluded.body)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, m := range rows {
		ref := strings.Trim(strings.TrimSpace(m.Ref), "<>")
		if ref == "" {
			continue
		}
		_, err = stmt.Exec(account, ref, m.Title, m.Body, expires, account, ref)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) IndexMeetings(account string, from, to time.Time, events []calendar.Event) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	scope := "ews:" + account
	expires := time.Now().Add(24 * time.Hour).Unix()
	if _, err = tx.Exec("UPDATE core_items SET expires=-1 WHERE source='calendar' AND scope=? AND expires>0 AND substr(body,1,10) BETWEEN ? AND ?", scope, from.Format(time.DateOnly), to.Add(-time.Nanosecond).Format(time.DateOnly)); err != nil {
		return err
	}
	for _, v := range events {
		if v.ID == "" {
			continue
		}
		start, end := v.StartDate, v.EndDate
		if !v.AllDay {
			start = v.Start.In(from.Location()).Format(time.RFC3339)
			end = v.End.In(from.Location()).Format(time.RFC3339)
		}
		if _, err = tx.Exec(coreInsert+"VALUES('calendar',?,?,?,?)"+coreConflict, scope, v.ID, v.Title, clipRunes(start+" "+end+" "+v.Place+" "+v.Notes, 32000)); err != nil {
			return err
		}
		if _, err = tx.Exec("UPDATE core_items SET expires=? WHERE source='calendar' AND scope=? AND ref=?", expires, scope, v.ID); err != nil {
			return err
		}
	}
	if _, err = tx.Exec("DELETE FROM core_items WHERE source='calendar' AND scope=? AND expires=-1", scope); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ForgetLiveCore(account string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("DELETE FROM desk_offline WHERE account=?", account); err != nil {
		return err
	}
	if _, err = tx.Exec("DELETE FROM desk_meetings WHERE account=?", account); err != nil {
		return err
	}
	if _, err = tx.Exec("DELETE FROM core_items WHERE expires>0 AND ((source='mail' AND scope=?) OR (source='calendar' AND scope=?))", account, "ews:"+account); err != nil {
		return err
	}
	return tx.Commit()
}
func (s *Store) ExpireCore() error {
	if _, err := s.db.Exec("DELETE FROM desk_offline WHERE expires<=unixepoch()"); err != nil {
		return err
	}
	if _, err := s.db.Exec("DELETE FROM desk_meetings WHERE expires<=unixepoch()"); err != nil {
		return err
	}
	_, err := s.db.Exec("DELETE FROM core_items WHERE expires>0 AND expires<=unixepoch()")
	return err
}
