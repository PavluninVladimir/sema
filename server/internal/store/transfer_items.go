package store

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"slices"
	"time"
)

func importTransfer(tx *sql.Tx, out *TransferReceipt, b TransferBundle, filter TransferTextFilter) error {
	if filter == nil || !validTransferSections(b.Sections) ||
		len(b.Tasks)+len(b.Calendar)+len(b.Notes)+len(b.Projects) > transferMaxItems ||
		len(b.Tasks) > 0 && !slices.Contains(b.Sections, "tasks") ||
		len(b.Calendar) > 0 && !slices.Contains(b.Sections, "calendar") ||
		len(b.Notes) > 0 && !slices.Contains(b.Sections, "notes") {
		return ErrTransferInvalid
	}
	projects := map[string]string{"": ""}
	required := map[string]bool{}
	for _, t := range b.Tasks {
		if t.Project != "" {
			required[t.Project] = true
		}
	}
	for _, n := range b.Notes {
		if n.Project != "" {
			required[n.Project] = true
		}
	}
	seen := map[string]bool{}
	insert := func(section, sourceID string, value any, create func(id string) error) (string, error) {
		key := section + "\x00" + sourceID
		if seen[key] {
			return "", ErrTransferInvalid
		}
		seen[key] = true
		id, inserted, err := saveTransferItem(tx, b.TransferIdentity, section, sourceID, hash([]byte(encode(value))), create)
		if err != nil {
			return "", err
		}
		counts := &out.Duplicates
		if inserted {
			counts = &out.Inserted
		}
		if count := counts.count(section); count != nil {
			*count++
		}
		return id, nil
	}
	for _, p := range b.Projects {
		if !required[p.SourceID] || !transferProjectValid(p, filter) {
			return ErrTransferInvalid
		}
		id, err := insert("projects", p.SourceID, p, func(id string) error {
			res, err := tx.Exec("INSERT INTO personal_projects(id,name) VALUES(?,?) ON CONFLICT(name) DO NOTHING", id, p.Name)
			if err == nil && !changed(res, nil) {
				return ErrTransferConflict
			}
			return err
		})
		if err != nil {
			return err
		}
		projects[p.SourceID] = id
	}
	for _, t := range b.Tasks {
		project, ok := projects[t.Project]
		if !ok || !transferTaskValid(t, filter) {
			return ErrTransferInvalid
		}
		_, err := insert("tasks", t.SourceID, t, func(id string) error {
			_, err := tx.Exec("INSERT INTO personal_tasks(id,title,due,project,started,done) VALUES(?,?,?,?,?,?)",
				id, t.Title, t.Due, project, t.Started, t.Done)
			return err
		})
		if err != nil {
			return err
		}
	}
	for _, c := range b.Calendar {
		e, valid := transferEvent(c, filter)
		if !valid {
			return ErrTransferInvalid
		}
		_, err := insert("calendar", c.SourceID, c, func(id string) error {
			e.ID, e.Revision = id, 1
			start, end, content, err := calendarFields(e)
			if err != nil {
				return err
			}
			_, err = tx.Exec("INSERT INTO calendar_events(id,calendar,remote_id,revision,date_only,start_at,end_at,content) VALUES(?,'local','',1,?,?,?,?)",
				id, e.AllDay, start, end, content)
			return err
		})
		if err != nil {
			return err
		}
	}
	for _, n := range b.Notes {
		project, ok := projects[n.Project]
		if !ok || !transferNoteValid(n, filter) {
			return ErrTransferInvalid
		}
		_, err := insert("notes", n.SourceID, n, func(id string) error {
			_, err := tx.Exec("INSERT INTO wiki_pages(id,project,title,body,updated) VALUES(?,?,?,?,?)",
				id, project, n.Title, n.Body, time.Now().Unix())
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func saveTransferItem(tx *sql.Tx, batch TransferIdentity, section, sourceID, digest string, create func(string) error) (string, bool, error) {
	var id, sourceDigest, localDigest string
	err := tx.QueryRow("SELECT destination_id,source_digest,local_digest FROM transfer_items WHERE source=? AND section=? AND source_id=?",
		batch.Source, section, sourceID).Scan(&id, &sourceDigest, &localDigest)
	if err == nil {
		local, err := transferItemDigest(tx, section, id)
		if err != nil || local != localDigest || sourceDigest != digest {
			return "", false, ErrTransferConflict
		}
		return id, false, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", false, err
	}
	id = rand.Text()
	if err := create(id); err != nil {
		return "", false, err
	}
	localDigest, err = transferItemDigest(tx, section, id)
	if err != nil {
		return "", false, err
	}
	_, err = tx.Exec("INSERT INTO transfer_items(source,section,source_id,destination_id,transfer_id,source_digest,local_digest) VALUES(?,?,?,?,?,?,?)",
		batch.Source, section, sourceID, id, batch.ID, digest, localDigest)
	return id, true, err
}

func transferItemDigest(tx *sql.Tx, section, id string) (string, error) {
	var q string
	switch section {
	case "projects":
		q = "SELECT json_array(name) FROM personal_projects WHERE id=?"
	case "tasks":
		q = "SELECT json_array(title,due,project,started,done,version) FROM personal_tasks WHERE id=?"
	case "calendar":
		q = "SELECT json_array(calendar,remote_id,invite_uid,revision,date_only,start_at,end_at,visible,hex(content)) FROM calendar_events WHERE id=?"
	case "notes":
		q = "SELECT json_array(project,title,body,version,updated) FROM wiki_pages WHERE id=?"
	default:
		return "", ErrTransferInvalid
	}
	var data string
	if err := tx.QueryRow(q, id).Scan(&data); err != nil {
		return "", err
	}
	return hash([]byte(data)), nil
}

func undoTransfer(tx *sql.Tx, id string) error {
	type item struct{ section, key, digest string }
	var items []item
	rows, err := tx.Query("SELECT section,destination_id,local_digest FROM transfer_items WHERE transfer_id=? ORDER BY section='projects'", id)
	if err != nil {
		return err
	}
	for rows.Next() {
		var row item
		if err := rows.Scan(&row.section, &row.key, &row.digest); err != nil {
			rows.Close()
			return err
		}
		items = append(items, row)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, row := range items {
		local, err := transferItemDigest(tx, row.section, row.key)
		if err != nil || local != row.digest {
			return ErrTransferConflict
		}
	}
	for _, row := range items {
		var q string
		switch row.section {
		case "tasks":
			q = "DELETE FROM personal_tasks WHERE id=?"
		case "calendar":
			q = "DELETE FROM calendar_events WHERE id=?"
		case "notes":
			q = "DELETE FROM wiki_pages WHERE id=?"
		case "projects":
			q = "DELETE FROM personal_projects WHERE id=? AND NOT EXISTS(SELECT 1 FROM personal_tasks WHERE project=personal_projects.id) AND NOT EXISTS(SELECT 1 FROM wiki_pages WHERE project=personal_projects.id)"
		default:
			return ErrTransferInvalid
		}
		if res, err := tx.Exec(q, row.key); err != nil {
			return err
		} else if !changed(res, nil) {
			return ErrTransferConflict
		}
	}
	_, err = tx.Exec("DELETE FROM transfer_items WHERE transfer_id=?", id)
	return err
}
