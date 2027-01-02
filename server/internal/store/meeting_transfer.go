package store

import (
	"database/sql"
	"errors"
	"slices"
)

// Только внутри транзакции переноса разрешается сменить проект у группы
// связанных объектов. Обычная форма по-прежнему проверяет все ограничения.
func (s *Store) migrateMeetingTransfer() error {
	if s.hasColumn("meeting_transfer_selection", "tree_root") {
		return nil
	}
	return s.workTx(func(tx *sql.Tx) error {
		_, err := tx.Exec(`
 CREATE TABLE IF NOT EXISTS meeting_transfer_selection(kind TEXT,id TEXT,project TEXT,PRIMARY KEY(kind,id));
 ALTER TABLE meeting_transfer_selection ADD COLUMN tree_root TEXT NOT NULL DEFAULT '';
 CREATE INDEX IF NOT EXISTS wiki_by_parent ON wiki_pages(parent);
 DROP TRIGGER work_move;
 CREATE TRIGGER work_move BEFORE UPDATE ON personal_tasks WHEN old.project<>new.project
 AND NOT EXISTS(SELECT 1 FROM meeting_transfer_selection WHERE kind='task' AND id=old.id AND project=new.project) BEGIN
 SELECT RAISE(ABORT,'Нельзя переносить часть группы или связанную задачу.') WHERE old.parent<>'' OR EXISTS(SELECT 1 FROM personal_tasks WHERE parent=old.id) OR EXISTS(SELECT 1 FROM work_links WHERE task=old.id);
 END;
 DROP TRIGGER wiki_move;
 CREATE TRIGGER wiki_move BEFORE UPDATE ON wiki_pages WHEN old.project<>new.project
 AND NOT EXISTS(SELECT 1 FROM meeting_transfer_selection WHERE kind='page' AND id=old.id AND tree_root<>'' AND project=new.project) BEGIN
 SELECT RAISE(ABORT,'Сначала отсоедините страницы и задачи.') WHERE old.parent<>'' OR EXISTS(SELECT 1 FROM wiki_pages WHERE parent=old.id) OR EXISTS(SELECT 1 FROM work_links WHERE page=old.id) OR EXISTS(SELECT 1 FROM wiki_edges WHERE old.id IN(src,dst));
 END;`)
		return err
	})
}

type MeetingObject struct {
	Kind, ID, Title, Parent, Project, Root string
	Depth                                  int
	Version                                int64
}

func (o MeetingObject) Key() string { return o.Kind + "_" + o.ID }

type meetingQuery interface {
	Query(string, ...any) (*sql.Rows, error)
}

func meetingObjects(db meetingQuery, k MeetingKey) ([]MeetingObject, error) {
	rows, err := db.Query(`
 WITH RECURSIVE roots AS (
   SELECT CASE WHEN t.parent='' THEN t.id ELSE t.parent END FROM meeting_tasks l
   JOIN personal_tasks t ON t.id=l.task WHERE l.source=? AND l.event=?
 ),
 tasks AS (SELECT id,title,parent,project,version FROM personal_tasks WHERE id IN (SELECT * FROM roots) OR parent IN (SELECT * FROM roots)),
 ancestors(id,parent) AS (
   SELECT id,parent FROM wiki_pages WHERE id IN (SELECT page FROM work_links JOIN tasks ON tasks.id=work_links.task)
   UNION SELECT p.id,p.parent FROM wiki_pages p JOIN ancestors a ON p.id=a.parent
 ),
 tree(id,root,depth,path) AS (
   SELECT id,id,0,hex(id) FROM ancestors WHERE parent=''
   UNION ALL SELECT p.id,t.root,t.depth+1,t.path||'/'||hex(p.id) FROM wiki_pages p JOIN tree t ON p.parent=t.id
 )
 SELECT kind,id,title,parent,project,version,root,depth FROM (
   SELECT 'task' kind,id,title,parent,project,version,CASE WHEN parent='' THEN id ELSE parent END root,
          parent<>'' depth,hex(parent)||'/'||hex(id) path FROM tasks
   UNION ALL
   SELECT 'page',p.id,p.title,p.parent,p.project,p.version,t.root,t.depth,t.path FROM wiki_pages p JOIN tree t ON t.id=p.id
 ) ORDER BY kind DESC,root,path`, k.Source, k.Event)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []MeetingObject
	for rows.Next() {
		var item MeetingObject
		if err := rows.Scan(&item.Kind, &item.ID, &item.Title, &item.Parent, &item.Project, &item.Version, &item.Root, &item.Depth); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Store) MeetingObjects(k MeetingKey) ([]MeetingObject, error) { return meetingObjects(s.db, k) }

func (s *Store) TransferMeetingProject(k MeetingKey, title, project string, version int64, shown []MeetingObject, selected map[string]bool) error {
	if k.Event == "" || k.Source == "" {
		return ErrCalendarRevision
	}
	return s.workTx(func(tx *sql.Tx) error {
		if project != "" {
			var ok bool
			if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM personal_projects WHERE id=?)", project).Scan(&ok); err != nil {
				return err
			}
			if !ok {
				return errors.New("Проект недоступен. Выберите другой проект.")
			}
		}
		if version == 0 {
			if err := calendarChange(tx.Exec("INSERT INTO meeting_bindings(source,event,project,title,version) VALUES(?,?,?,?,1) ON CONFLICT DO NOTHING", k.Source, k.Event, project, title)); err != nil {
				return err
			}
		} else if err := calendarChange(tx.Exec("UPDATE meeting_bindings SET project=?,title=?,version=version+1 WHERE source=? AND event=? AND version=? AND cancelled=0", project, title, k.Source, k.Event, version)); err != nil {
			return err
		}
		current, err := meetingObjects(tx, k)
		if err != nil {
			return err
		}
		if !slices.Equal(current, shown) {
			return ErrCalendarRevision
		}
		for _, item := range current {
			if item.Kind == "page" && selected[item.Key()] != selected["page_"+item.Root] {
				return errors.New("Выберите всё дерево Вики или снимите отметку с корневой страницы.")
			}
			if !selected[item.Key()] || item.Project == project {
				continue
			}
			if _, err := tx.Exec("INSERT INTO meeting_transfer_selection(kind,id,project,tree_root) VALUES(?,?,?,?)", item.Kind, item.ID, project, item.Root); err != nil {
				return err
			}
		}
		var split bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM personal_tasks t JOIN personal_tasks p ON t.parent=p.id
 LEFT JOIN meeting_transfer_selection c ON c.kind='task' AND c.id=t.id
 LEFT JOIN meeting_transfer_selection r ON r.kind='task' AND r.id=p.id
 WHERE (c.id IS NOT NULL OR r.id IS NOT NULL) AND COALESCE(c.project,t.project)<>COALESCE(r.project,p.project))`).Scan(&split); err != nil {
			return err
		}
		if split {
			return errors.New("Выберите задачу вместе со всеми подзадачами или снимите отметки со всей группы.")
		}
		for _, item := range current {
			if !selected[item.Key()] || item.Project == project {
				continue
			}
			q := "UPDATE personal_tasks SET project=?,version=version+1 WHERE id=? AND version=?"
			if item.Kind == "page" {
				q = "UPDATE wiki_pages SET project=?,updated=unixepoch(),version=version+1 WHERE id=? AND version=?"
			}
			if err := calendarChange(tx.Exec(q, project, item.ID, item.Version)); err != nil {
				return err
			}
		}
		_, err = tx.Exec("DELETE FROM meeting_transfer_selection")
		return err
	})
}
