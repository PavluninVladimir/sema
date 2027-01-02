package store

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

// Схема ставится целиком, в том числе при обновлении старого профиля.
func (s *Store) migrateKnowledge() error {
	tx, e := s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var installed bool
	if e = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE name='work_numbers')").Scan(&installed); e != nil || installed {
		return e
	}
	_, e = tx.Exec(`
ALTER TABLE personal_projects ADD COLUMN code TEXT NOT NULL DEFAULT '';
ALTER TABLE personal_projects ADD COLUMN goal TEXT NOT NULL DEFAULT '';
ALTER TABLE personal_projects ADD COLUMN details TEXT NOT NULL DEFAULT '';
ALTER TABLE personal_projects ADD COLUMN owner TEXT NOT NULL DEFAULT 'Я';
ALTER TABLE personal_projects ADD COLUMN lead TEXT NOT NULL DEFAULT '';
ALTER TABLE personal_projects ADD COLUMN members TEXT NOT NULL DEFAULT '';
ALTER TABLE personal_projects ADD COLUMN deadline TEXT NOT NULL DEFAULT '';
ALTER TABLE personal_projects ADD COLUMN phase TEXT NOT NULL DEFAULT 'Планирование';
ALTER TABLE personal_projects ADD COLUMN version INTEGER NOT NULL DEFAULT 1;
UPDATE personal_projects SET code='P-'||rowid;
CREATE UNIQUE INDEX project_code ON personal_projects(code COLLATE NOCASE) WHERE code<>'';
CREATE TRIGGER project_default AFTER INSERT ON personal_projects WHEN new.code='' BEGIN
 UPDATE personal_projects SET code='P-'||new.rowid WHERE id=new.id;
END;
ALTER TABLE personal_tasks ADD COLUMN reminder TEXT NOT NULL DEFAULT '';
ALTER TABLE personal_tasks ADD COLUMN zone TEXT NOT NULL DEFAULT '';
ALTER TABLE personal_tasks ADD COLUMN parent TEXT NOT NULL DEFAULT '';
ALTER TABLE personal_tasks ADD COLUMN details TEXT NOT NULL DEFAULT '';
ALTER TABLE personal_tasks ADD COLUMN assignee TEXT NOT NULL DEFAULT '';
ALTER TABLE personal_tasks ADD COLUMN priority INTEGER NOT NULL DEFAULT 2;
ALTER TABLE personal_tasks ADD COLUMN checklist TEXT NOT NULL DEFAULT '[]';
ALTER TABLE personal_tasks ADD COLUMN comments TEXT NOT NULL DEFAULT '';
CREATE INDEX task_parent ON personal_tasks(parent);
CREATE TABLE work_numbers(number INTEGER PRIMARY KEY AUTOINCREMENT,task TEXT UNIQUE,created INTEGER DEFAULT(unixepoch()));
INSERT INTO work_numbers(task) SELECT id FROM personal_tasks ORDER BY rowid;
CREATE TABLE task_history(task TEXT,version INTEGER,stamp INTEGER DEFAULT(unixepoch()),author TEXT DEFAULT 'Я',snapshot TEXT,PRIMARY KEY(task,version));
INSERT INTO task_history(task,version,snapshot) SELECT id,version,json_object('Название',title,'Проект',project,'Срок',due,'В работе',started,'Готово',done) FROM personal_tasks;
CREATE TABLE work_links(task TEXT,page TEXT,PRIMARY KEY(task,page));
CREATE INDEX work_page ON work_links(page);
CREATE TABLE work_imports(source TEXT PRIMARY KEY,page TEXT NOT NULL);
CREATE TABLE work_sources(page TEXT,item TEXT,task TEXT,PRIMARY KEY(page,item));
CREATE TRIGGER work_link BEFORE INSERT ON work_links BEGIN
 SELECT RAISE(ABORT,'Выберите задачу и страницу одного проекта.') WHERE NOT EXISTS(SELECT 1 FROM personal_tasks t JOIN wiki_pages w ON w.project=t.project WHERE t.id=new.task AND w.id=new.page);
END;
CREATE TRIGGER work_created AFTER INSERT ON personal_tasks BEGIN
 INSERT INTO work_numbers(task) VALUES(new.id);
END;
CREATE TRIGGER work_delete BEFORE DELETE ON personal_tasks BEGIN
 SELECT RAISE(ABORT,'Сначала удалите подзадачи.') WHERE EXISTS(SELECT 1 FROM personal_tasks WHERE parent=old.id);
 DELETE FROM work_links WHERE task=old.id;
END;
CREATE TRIGGER work_move BEFORE UPDATE ON personal_tasks WHEN old.project<>new.project BEGIN
 SELECT RAISE(ABORT,'Нельзя переносить часть группы или связанную задачу.') WHERE old.parent<>'' OR EXISTS(SELECT 1 FROM personal_tasks WHERE parent=old.id) OR EXISTS(SELECT 1 FROM work_links WHERE task=old.id);
END;
ALTER TABLE wiki_pages ADD COLUMN parent TEXT NOT NULL DEFAULT '';
ALTER TABLE wiki_pages ADD COLUMN favorite INTEGER NOT NULL DEFAULT 0;
CREATE TABLE wiki_history(page TEXT,version INTEGER,project TEXT,title TEXT,body TEXT,stamp INTEGER,author TEXT DEFAULT 'Я',PRIMARY KEY(page,version));
INSERT INTO wiki_history(page,version,project,title,body,stamp) SELECT id,version,project,title,body,updated FROM wiki_pages;
CREATE TABLE wiki_edges(src TEXT,dst TEXT,PRIMARY KEY(src,dst));
CREATE TRIGGER wiki_revision AFTER UPDATE OF title,body,project,parent,favorite ON wiki_pages WHEN old.version=new.version BEGIN
 UPDATE wiki_pages SET version=old.version+1,updated=unixepoch() WHERE id=new.id;
END;
CREATE TRIGGER wiki_move BEFORE UPDATE ON wiki_pages WHEN old.project<>new.project BEGIN
 SELECT RAISE(ABORT,'Сначала отсоедините страницы и задачи.') WHERE old.parent<>'' OR EXISTS(SELECT 1 FROM wiki_pages WHERE parent=old.id) OR EXISTS(SELECT 1 FROM work_links WHERE page=old.id) OR EXISTS(SELECT 1 FROM wiki_edges WHERE old.id IN(src,dst));
END;
`)
	if e != nil {
		return e
	}
	for _, op := range []string{"INSERT", "UPDATE"} {
		guard := ""
		if op == "UPDATE" {
			guard = " WHEN old.version<>new.version"
		}
		_, e = tx.Exec(`
` + taskCheckTrigger(op, "") + `
CREATE TRIGGER work_history_` + op + ` AFTER ` + op + ` ON personal_tasks BEGIN
 INSERT INTO task_history(task,version,snapshot) VALUES(new.id,new.version,json_object('Название',new.title,'Описание',new.details,'Проект',new.project,'Исполнитель',new.assignee,'Срок',new.due,'Приоритет',new.priority,'В работе',new.started,'Готово',new.done,'Пункты',json(new.checklist),'Комментарии',new.comments));
END;
CREATE TRIGGER wiki_check_` + op + ` BEFORE ` + op + ` ON wiki_pages WHEN new.parent<>'' BEGIN
 SELECT RAISE(ABORT,'Проверьте проект и вложенность страниц.') WHERE NOT EXISTS(SELECT 1 FROM wiki_pages WHERE id=new.parent AND project=new.project) OR EXISTS(
 WITH RECURSIVE tree(id) AS (SELECT new.parent UNION SELECT parent FROM wiki_pages JOIN tree ON wiki_pages.id=tree.id WHERE parent<>'') SELECT 1 FROM tree WHERE id=new.id);
END;
CREATE TRIGGER wiki_history_` + op + ` AFTER ` + op + ` ON wiki_pages` + guard + ` BEGIN
 INSERT INTO wiki_history(page,version,project,title,body,stamp) VALUES(new.id,new.version,new.project,new.title,new.body,new.updated);
END;`)
		if e != nil {
			return e
		}
	}
	if _, e = tx.Exec(shareSchema); e != nil {
		return e
	}
	return tx.Commit()
}

func validDay(day string) bool {
	if day == "" {
		return true
	}
	_, e := time.Parse(time.DateOnly, day)
	return e == nil
}

func (s *Store) SaveProject(p PersonalProject) error {
	p.Name = strings.TrimSpace(p.Name)
	p.Code = strings.ToUpper(strings.TrimSpace(p.Code))
	if p.ID == "" || p.Name == "" || len([]rune(p.Name)) > 80 || !validDay(p.Deadline) || strings.TrimSpace(p.Owner) == "" {
		return errors.New("Проверьте название, владельца и срок проекта.")
	}
	switch p.Phase {
	case "Планирование", "В работе", "Пауза", "Завершён":
	default:
		return errors.New("Выберите статус проекта.")
	}
	if p.Code == "" {
		p.Code = p.ID
	}
	if p.Version == 0 && p.CustomFields == "" {
		p.CustomFields = "[]"
	}
	args := []any{p.Name, p.Code, p.Goal, p.Details, p.Owner, p.Lead, p.Members, p.Deadline, p.Phase, p.MeetingColor, p.CustomFields, p.ID}
	q := "INSERT INTO personal_projects(name,code,goal,details,owner,lead,members,deadline,phase,meeting_color,custom_fields,id) VALUES(?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT DO NOTHING"
	if p.Version > 0 {
		q = "UPDATE personal_projects SET name=?,code=?,goal=?,details=?,owner=?,lead=?,members=?,deadline=?,phase=?,meeting_color=?,custom_fields=COALESCE(NULLIF(?, ''), custom_fields),version=version+1 WHERE id=? AND version=?"
		args = append(args, p.Version)
	}
	r, e := s.db.Exec(q, args...)
	if e != nil {
		return e
	}
	if n, _ := r.RowsAffected(); n == 1 {
		return nil
	}
	if p.Version == 0 {
		all, e := s.PersonalProjects()
		if e != nil {
			return e
		}
		p.Version = 1
		for _, v := range all {
			if v == p {
				return nil
			}
		}
	}
	return errors.New("Проект изменился либо название или код уже заняты.")
}

func (s *Store) workTx(fn func(*sql.Tx) error) error {
	tx, e := s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = fn(tx); e != nil {
		return e
	}
	return tx.Commit()
}

func taskCheckTrigger(op, exclude string) string {
	return `CREATE TRIGGER work_check_` + op + ` BEFORE ` + op + ` ON personal_tasks BEGIN
 SELECT RAISE(ABORT,'Подзадача должна принадлежать проекту родителя. Допустим один уровень.') WHERE new.parent<>'' AND (new.id=new.parent OR NOT EXISTS(SELECT 1 FROM personal_tasks WHERE id=new.parent AND project=new.project AND parent='') OR EXISTS(SELECT 1 FROM personal_tasks WHERE parent=new.id));
 SELECT RAISE(ABORT,'Сначала верните родительскую задачу в работу.') WHERE new.done=0 AND EXISTS(SELECT 1 FROM personal_tasks WHERE id=new.parent AND done=1);
 SELECT RAISE(ABORT,'Сначала завершите открытые пункты чек-листа.') WHERE new.done` + exclude + ` AND EXISTS(SELECT 1 FROM json_each(new.checklist) WHERE NOT json_extract(value,'$.Done'));
 SELECT RAISE(ABORT,'Сначала завершите открытые подзадачи.') WHERE new.done` + exclude + ` AND EXISTS(SELECT 1 FROM personal_tasks WHERE parent=new.id AND done=0);
END;
`
}
