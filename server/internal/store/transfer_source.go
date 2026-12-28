package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/workspace"
	"github.com/google/uuid"
)

type TransferTextFilter func(string) bool

func transferSourcePolicy(tx *sql.Tx) (TransferSource, error) {
	var source TransferSource
	var blocked string
	if err := tx.QueryRow("SELECT id,blocked FROM workspace WHERE singleton=1").Scan(&source.Workspace, &blocked); err != nil {
		return source, err
	}
	mode, err := transferMode(tx)
	if err != nil {
		return source, err
	}
	source.Mode = ProfileLocal
	if mode == ProfileNormal || mode == ProfileHybrid {
		source.Mode = mode
	}
	if !transferWorkspaceID.MatchString(source.Workspace) {
		return TransferSource{}, ErrWorkspaceAccess
	}
	var actions []workspace.Action
	if err := json.Unmarshal([]byte(blocked), &actions); err != nil || mode != ProfileNormal ||
		slices.Contains(actions, workspace.Export) || slices.Contains(actions, workspace.Share) {
		return source, ErrWorkspaceAccess
	}
	return source, nil
}

func (s *Store) TransferSource(filter TransferTextFilter) (TransferSource, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return TransferSource{}, err
	}
	defer tx.Rollback()
	source, policy := transferSourcePolicy(tx)
	if policy != nil && !errors.Is(policy, ErrWorkspaceAccess) {
		return source, policy
	}
	for _, id := range transferSections {
		section := TransferSection{ID: id}
		if policy != nil {
			section.Reason = "режим или правила профиля закрывают отправку"
		} else {
			bundle := TransferBundle{Sections: []string{id}}
			err := collectTransfer(tx, &bundle, filter)
			if errors.Is(err, ErrTransferLarge) {
				section.Reason = "раздел превышает предел одного переноса"
			} else if err != nil {
				return source, err
			} else {
				section.Count = len(bundle.Tasks) + len(bundle.Calendar) + len(bundle.Notes)
				section.Available = true
			}
		}
		source.Sections = append(source.Sections, section)
	}
	return source, nil
}

func (s *Store) PrepareTransferSource(id, destination string, sections []string, expires time.Time, filter TransferTextFilter) (TransferPlan, error) {
	plan := TransferPlan{TransferIdentity: TransferIdentity{ID: id, Destination: destination}}
	now := time.Now().UTC()
	if !validID(id) || !transferWorkspaceID.MatchString(destination) || !validTransferSections(sections) {
		return plan, ErrTransferInvalid
	}
	if !expires.After(now) {
		return plan, ErrTransferExpired
	}
	plan.Expires = minTime(expires.UTC(), now.Add(TransferTTL))
	sections = orderedTransferSections(sections)
	tx, err := s.db.Begin()
	if err != nil {
		return plan, err
	}
	defer tx.Rollback()
	if err = lockSettingVersions(tx); err != nil {
		return plan, err
	}
	source, err := transferSourcePolicy(tx)
	if err != nil {
		return plan, err
	}
	if source.Workspace == destination {
		return plan, ErrTransferInvalid
	}
	plan.Source = source.Workspace
	plan.Revision = uuid.NewString()
	bundle := TransferBundle{TransferIdentity: plan.TransferIdentity, TransferVersion: plan.TransferVersion, Sections: sections}
	if err := collectTransfer(tx, &bundle, filter); err != nil {
		return plan, err
	}
	plan.Digest = bundle.digest()
	var existingDestination, existingSections, existingRevision, existingDigest, existingExpiry string
	var revoked bool
	err = tx.QueryRow("SELECT destination,sections,revision,digest,expires,revoked FROM transfer_plans WHERE id=?", id).
		Scan(&existingDestination, &existingSections, &existingRevision, &existingDigest, &existingExpiry, &revoked)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		_, err = tx.Exec("INSERT INTO transfer_plans(id,destination,sections,revision,digest,expires) VALUES(?,?,?,?,?,?)",
			id, destination, encode(sections), plan.Revision, plan.Digest, plan.Expires.Format(time.RFC3339Nano))
	case err == nil:
		if revoked {
			return plan, ErrWorkspaceAccess
		}
		plan.Expires, err = time.Parse(time.RFC3339Nano, existingExpiry)
		if err != nil {
			return plan, err
		}
		if !time.Now().Before(plan.Expires) {
			return plan, ErrTransferExpired
		}
		bundle.Revision = existingRevision
		if existingDestination != destination || existingSections != encode(sections) || existingDigest != bundle.digest() {
			return plan, ErrTransferConflict
		}
		plan.Revision, plan.Digest = existingRevision, existingDigest
	}
	if err != nil {
		return plan, err
	}
	counts := TransferCounts{len(bundle.Tasks), len(bundle.Calendar), len(bundle.Notes)}
	for _, section := range sections {
		plan.Sections = append(plan.Sections, TransferSection{ID: section, Count: *counts.count(section), Available: true})
	}
	return plan, tx.Commit()
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func (s *Store) TransferExport(id, revision string, filter TransferTextFilter) (TransferBundle, error) {
	var b TransferBundle
	if !validID(id) || !validID(revision) {
		return b, ErrTransferInvalid
	}
	tx, err := startTransferWrite(s)
	if err != nil {
		return b, err
	}
	defer tx.Rollback()
	source, err := transferSourcePolicy(tx)
	if err != nil {
		return b, err
	}
	var sections, expires string
	var revoked bool
	err = tx.QueryRow("SELECT destination,revision,digest,sections,expires,revoked FROM transfer_plans WHERE id=?", id).
		Scan(&b.Destination, &b.Revision, &b.Digest, &sections, &expires, &revoked)
	if errors.Is(err, sql.ErrNoRows) || revoked {
		return b, ErrWorkspaceAccess
	}
	if err != nil {
		return b, err
	}
	until, err := time.Parse(time.RFC3339Nano, expires)
	if err != nil || !time.Now().Before(until) {
		return b, ErrTransferExpired
	}
	if b.Revision != revision || json.Unmarshal([]byte(sections), &b.Sections) != nil || !validTransferSections(b.Sections) {
		return b, ErrTransferConflict
	}
	b.ID, b.Source = id, source.Workspace
	if err := collectTransfer(tx, &b, filter); err != nil {
		return b, err
	}
	if b.Digest != b.digest() {
		return b, ErrTransferConflict
	}
	if err = tx.Commit(); err != nil {
		return b, err
	}

	// После чтения снимка отзыв или смена режима могли уже сохраниться.
	final, err := s.db.Begin()
	if err != nil {
		return b, err
	}
	defer final.Rollback()
	if current, err := transferSourcePolicy(final); err != nil || current.Workspace != b.Source {
		return b, ErrWorkspaceAccess
	}
	err = final.QueryRow("SELECT revoked FROM transfer_plans WHERE id=? AND revision=? AND digest=?", id, revision, b.Digest).Scan(&revoked)
	if err != nil || revoked {
		return b, ErrWorkspaceAccess
	}
	if !time.Now().Before(until) {
		return b, ErrTransferExpired
	}
	return b, nil
}

func (s *Store) RevokeTransferSource(id string) error {
	if !validID(id) {
		return ErrTransferInvalid
	}
	_, err := s.db.Exec("UPDATE transfer_plans SET revoked=1 WHERE id=?", id)
	return err
}

func collectTransfer(tx *sql.Tx, b *TransferBundle, filter TransferTextFilter) error {
	b.Projects, b.Tasks, b.Calendar, b.Notes = []TransferProject{}, []TransferTask{}, []TransferCalendar{}, []TransferNote{}
	if filter == nil {
		return ErrWorkspaceAccess
	}
	projects := map[string]string{}
	size := 0
	addSize := func(item any) error {
		size += len(encode(item))
		if size > TransferMaxBytes {
			return ErrTransferLarge
		}
		return nil
	}
	read := func(query string, visit func(*sql.Rows) error) error {
		rows, err := tx.Query(query)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			if err := visit(rows); err != nil {
				return err
			}
			if len(projects)+len(b.Tasks)+len(b.Calendar)+len(b.Notes) > transferMaxItems {
				return ErrTransferLarge
			}
		}
		return rows.Err()
	}
	if slices.Contains(b.Sections, "tasks") {
		err := read("SELECT t.id,t.title,t.due,t.project,t.started,t.done,coalesce(p.name,'') FROM personal_tasks t LEFT JOIN personal_projects p ON p.id=t.project ORDER BY t.id", func(rows *sql.Rows) error {
			var t TransferTask
			var projectName string
			if err := rows.Scan(&t.SourceID, &t.Title, &t.Due, &t.Project, &t.Started, &t.Done, &projectName); err != nil {
				return err
			}
			if transferTaskValid(t, filter) && collectTransferProject(projects, t.Project, projectName, filter) {
				if err := addSize(t); err != nil {
					return err
				}
				b.Tasks = append(b.Tasks, t)
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	if slices.Contains(b.Sections, "calendar") {
		err := read("SELECT content FROM calendar_events WHERE calendar='local' AND visible=1 ORDER BY id", func(rows *sql.Rows) error {
			var raw []byte
			var e calendar.Event
			if err := rows.Scan(&raw); err != nil {
				return err
			}
			if err := json.Unmarshal(raw, &e); err != nil {
				return err
			}
			if e.Calendar != "local" || e.RemoteID != "" || e.InviteUID != "" || e.ReservationKey != "" ||
				e.SourceMessage != 0 || e.RecurringID != "" || len(e.Recurrence) != 0 || e.AgendaUnconfirmed {
				return nil
			}
			item := TransferCalendar{SourceID: e.ID, Title: e.Title, AllDay: e.AllDay, Busy: !e.AgendaFree, Zone: e.Zone}
			if e.AllDay {
				item.StartDate, item.EndDate = e.StartDate, e.EndDate
			} else {
				item.Start, item.End = e.Start.UTC().Format(time.RFC3339Nano), e.End.UTC().Format(time.RFC3339Nano)
			}
			if _, valid := transferEvent(item, filter); valid {
				if err := addSize(item); err != nil {
					return err
				}
				b.Calendar = append(b.Calendar, item)
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	if slices.Contains(b.Sections, "notes") {
		err := read("SELECT n.id,n.title,n.body,n.project,coalesce(p.name,'') FROM wiki_pages n LEFT JOIN personal_projects p ON p.id=n.project ORDER BY n.id", func(rows *sql.Rows) error {
			var note TransferNote
			var projectName string
			if err := rows.Scan(&note.SourceID, &note.Title, &note.Body, &note.Project, &projectName); err != nil {
				return err
			}
			if transferNoteValid(note, filter) && collectTransferProject(projects, note.Project, projectName, filter) {
				if err := addSize(note); err != nil {
					return err
				}
				b.Notes = append(b.Notes, note)
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	for id, name := range projects {
		b.Projects = append(b.Projects, TransferProject{id, name})
	}
	slices.SortFunc(b.Projects, func(a, b TransferProject) int { return strings.Compare(a.SourceID, b.SourceID) })
	if b.applyRequestSize() > TransferMaxBytes {
		return ErrTransferLarge
	}
	return nil
}

func collectTransferProject(projects map[string]string, id, name string, filter TransferTextFilter) bool {
	if id == "" {
		return true
	}
	if !transferProjectValid(TransferProject{id, name}, filter) {
		return false
	}
	projects[id] = name
	return true
}

func transferTitle(s string, max int) bool {
	n := utf8.RuneCountInString(s)
	return strings.TrimSpace(s) == s && n >= 1 && n <= max && utf8.ValidString(s)
}

func transferProjectValid(p TransferProject, filter TransferTextFilter) bool {
	return transferRef(p.SourceID) && transferTitle(p.Name, 80) && filter(p.Name)
}

func transferTaskValid(t TransferTask, filter TransferTextFilter) bool {
	return transferRef(t.SourceID) && transferTitle(t.Title, 4096) && (t.Due == "" || transferDay(t.Due)) && filter(t.Title)
}

func transferNoteValid(n TransferNote, filter TransferTextFilter) bool {
	return transferRef(n.SourceID) && transferTitle(n.Title, 180) && utf8.ValidString(n.Body) && len(n.Body) <= 128<<10 && filter(n.Title+"\n"+n.Body)
}

func transferEvent(c TransferCalendar, filter TransferTextFilter) (calendar.Event, bool) {
	e := calendar.Event{Calendar: "local", Title: c.Title, Zone: c.Zone, AllDay: c.AllDay, AgendaFree: !c.Busy}
	if !transferRef(c.SourceID) || !transferTitle(c.Title, 1024) || !filter(c.Title) {
		return e, false
	}
	if c.Zone != "" {
		if _, err := time.LoadLocation(c.Zone); err != nil || c.Zone == "Local" {
			return e, false
		}
	}
	if c.AllDay {
		e.StartDate, e.EndDate = c.StartDate, c.EndDate
		return e, c.Start == "" && c.End == "" && transferDay(c.StartDate) && transferDay(c.EndDate) && c.EndDate > c.StartDate
	}
	if e.Zone == "" {
		e.Zone = "UTC"
	}
	start, err := time.Parse(time.RFC3339Nano, c.Start)
	if err != nil {
		return e, false
	}
	end, err := time.Parse(time.RFC3339Nano, c.End)
	e.Start, e.End = start.UTC(), end.UTC()
	return e, err == nil && !start.IsZero() && end.After(start) && c.StartDate == "" && c.EndDate == ""
}
