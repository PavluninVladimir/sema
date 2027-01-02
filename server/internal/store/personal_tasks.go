package store

import (
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// PersonalTask принадлежит владельцу этой базы. Движок расписаний читает
// только tasks и не получает текст личных дел в качестве инструкций.
type PersonalTask struct {
	Cancelled                           bool            `json:"-"`
	NewSignal                           *PersonalSignal `json:"-"`
	Reminder, Zone                      string
	ID, Title, Due, Project             string
	Parent, Details, Assignee, Comments string
	Priority                            int
	Number, Created                     int64
	Checks                              []CheckItem
	Started                             bool
	Done                                bool
	Version                             int64
}

var ErrPersonalTaskChanged = errors.New("Дело уже изменено или удалено. Откройте список заново.")

func (s *Store) PersonalTasks(done bool) ([]PersonalTask, error) {
	rows, err := s.db.Query(`SELECT id,title,due,done,version,project,started,parent,details,assignee,priority,checklist,comments,number,created,reminder,zone,cancelled FROM personal_tasks JOIN work_numbers ON task=id
 WHERE done=? ORDER BY due='',due, number DESC`, done)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var tasks []PersonalTask
	for rows.Next() {
		var t PersonalTask
		var checks string
		if err := rows.Scan(&t.ID, &t.Title, &t.Due, &t.Done, &t.Version, &t.Project, &t.Started, &t.Parent, &t.Details, &t.Assignee, &t.Priority, &checks, &t.Comments, &t.Number, &t.Created, &t.Reminder, &t.Zone, &t.Cancelled); err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(checks), &t.Checks); err != nil {
			return nil, err
		}
		tasks = append(tasks, t)
	}
	return tasks, rows.Err()
}

func (s *Store) PersonalTask(id string) (PersonalTask, error) {
	var t PersonalTask
	var checks string
	err := s.db.QueryRow("SELECT id,title,due,done,version,project,started,parent,details,assignee,priority,checklist,comments,number,created,reminder,zone,cancelled FROM personal_tasks JOIN work_numbers ON task=id WHERE id=?", id).Scan(&t.ID, &t.Title, &t.Due, &t.Done, &t.Version, &t.Project, &t.Started, &t.Parent, &t.Details, &t.Assignee, &t.Priority, &checks, &t.Comments, &t.Number, &t.Created, &t.Reminder, &t.Zone, &t.Cancelled)
	if err == nil {
		err = json.Unmarshal([]byte(checks), &t.Checks)
	}
	return t, err
}

// У новой формы один идентификатор на все повторы отправки. Правка,
// завершение и удаление проверяют версию атомарно в запросе.
func (s *Store) SavePersonalTask(t PersonalTask) error {
	return s.SaveTaskLinked(t, "")
}

type CheckItem struct {
	Text string
	Done bool
}

func (s *Store) SaveTaskLinked(t PersonalTask, page string) error {
	save := func(tx *sql.Tx) error {
		if e := writeTask(tx, t); e != nil {
			return e
		}
		if err := addSignal(tx, t); err != nil {
			return err
		}
		if page != "" {
			return linkWork(tx, t.ID, page, true)
		}
		return nil
	}
	err := s.workTx(save)
	// В WAL параллельная доставка может сменить снимок БД между чтением
	// и записью. После отката повторяем сохранение целиком со свежим снимком.
	for attempt := 1; err != nil && attempt <= 3; attempt++ {
		var busy *sqlite.Error
		if !errors.As(err, &busy) || busy.Code()&0xff != sqlite3.SQLITE_BUSY {
			break
		}
		time.Sleep(time.Duration(attempt) * 5 * time.Millisecond)
		err = s.workTx(save)
	}
	if err == nil {
		s.signalChanged()
	}
	return err
}

func writeTask(tx *sql.Tx, t PersonalTask) error {
	t.Title = strings.TrimSpace(t.Title)
	if t.Priority == 0 {
		t.Priority = 2
	}
	if t.Title == "" || t.ID == "" || t.Version < 0 || t.Priority < 1 || t.Priority > 3 || !validDay(t.Due) {
		return errors.New("Проверьте название, приоритет и дату задачи.")
	}
	if t.Project != "" {
		var ok bool
		if e := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM personal_projects WHERE id=?)", t.Project).Scan(&ok); e != nil {
			return e
		}
		if !ok {
			return errors.New("Проект не найден.")
		}
	}
	if t.Checks == nil {
		t.Checks = []CheckItem{}
	}
	for _, item := range t.Checks {
		if strings.TrimSpace(item.Text) == "" {
			return errors.New("Введите текст пункта.")
		}
		if t.Done && !t.Cancelled && !item.Done {
			return errors.New("Остался пункт «" + item.Text + "».")
		}
	}
	if t.Done && !t.Cancelled {
		var title string
		e := tx.QueryRow("SELECT title FROM personal_tasks WHERE parent=? AND done=0 LIMIT 1", t.ID).Scan(&title)
		if e == nil {
			return errors.New("Завершите подзадачу «" + title + "».")
		}
		if e != sql.ErrNoRows {
			return e
		}
	}
	args := []any{t.Title, t.Due, t.Project, t.Started, t.Done, t.Parent, t.Details, t.Assignee, t.Priority, encode(t.Checks), t.Comments, t.Reminder, t.Zone, t.ID}
	if t.Version == 0 {
		r, e := tx.Exec("INSERT INTO personal_tasks(title,due,project,started,done,parent,details,assignee,priority,checklist,comments,reminder,zone,id) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO NOTHING", args...)
		if e != nil {
			return e
		}
		if n, _ := r.RowsAffected(); n == 1 {
			return taskReminder(tx, t)
		}
		var match bool
		if e = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM personal_tasks WHERE title=? AND due=? AND project=? AND started=? AND done=? AND parent=? AND details=? AND assignee=? AND priority=? AND checklist=? AND comments=? AND reminder=? AND zone=? AND id=? AND version=1)", args...).Scan(&match); e != nil {
			return e
		}
		if match {
			return nil
		}
		return ErrPersonalTaskChanged
	}
	r, e := tx.Exec("UPDATE personal_tasks SET title=?,due=?,project=?,started=?,done=?,parent=?,details=?,assignee=?,priority=?,checklist=?,comments=?,reminder=?,zone=?,version=version+1,cancelled=CASE WHEN ?5 THEN cancelled ELSE 0 END WHERE id=? AND version=? AND parent=?", append(args, t.Version, t.Parent)...)
	if e != nil {
		return e
	}
	if e = personalTaskResult(r.RowsAffected()); e != nil {
		return e
	}
	return taskReminder(tx, t)
}

// Преобразование использует исходную версию и данные из базы, а не поля клиента.
func (s *Store) ConvertCheck(id string, version int64, index int, assignee, due string) error {
	t, e := s.PersonalTask(id)
	if e != nil || version != t.Version || index < 0 || index >= len(t.Checks) {
		return ErrPersonalTaskChanged
	}
	item := t.Checks[index]
	child := PersonalTask{ID: rand.Text(), Title: item.Text, Done: item.Done, Parent: id, Project: t.Project, Due: due, Assignee: assignee}
	t.Checks = append(t.Checks[:index], t.Checks[index+1:]...)
	return s.workTx(func(tx *sql.Tx) error {
		if e := writeTask(tx, child); e != nil {
			return e
		}
		return writeTask(tx, t)
	})
}

func (s *Store) DuplicateTask(id string, version int64, newID string) error {
	t, e := s.PersonalTask(id)
	if e != nil || version != t.Version || newID == "" {
		return ErrPersonalTaskChanged
	}
	t.ID = newID
	t.Version = 0
	t.Started = false
	t.Done = false
	t.Comments = ""
	for i := range t.Checks {
		t.Checks[i].Done = false
	}
	return s.SavePersonalTask(t)
}

func (s *Store) DeletePersonalTask(id string, version int64) error {
	return s.workTx(func(tx *sql.Tx) error {
		res, e := tx.Exec("DELETE FROM personal_tasks WHERE id=? AND version=?", id, version)
		if e != nil {
			return e
		}
		if e = personalTaskResult(res.RowsAffected()); e != nil {
			return e
		}
		return taskReminder(tx, PersonalTask{ID: id})
	})
}

// В уведомлении нет названия и описания личной задачи.
func taskReminder(tx *sql.Tx, t PersonalTask) error {
	key := "personal:" + t.ID
	now := time.Now().UTC().Format(time.RFC3339)
	if _, e := tx.Exec("UPDATE notifications SET state=?,updated=? WHERE key=? AND state='open'", NotifyReplaced, now, key); e != nil {
		return e
	}
	if t.Reminder == "" || t.Done {
		return nil
	}
	days, ok := map[string]int{"В день срока": 0, "За день": 1, "За неделю": 7}[t.Reminder]
	zone, e := time.LoadLocation(t.Zone)
	if e != nil || !ok || t.Due == "" {
		return errors.New("Укажите срок и часовой пояс для напоминания.")
	}
	date, e := time.ParseInLocation(time.DateOnly, t.Due, zone)
	if e != nil {
		return e
	}
	due := time.Date(date.Year(), date.Month(), date.Day(), 9, 0, 0, 0, zone)
	remind := due.AddDate(0, 0, -days)
	if remind.Before(time.Now()) {
		return nil
	}
	_, e = tx.Exec("INSERT INTO notifications(key,source,title,due,remind_at,ref,created,updated) VALUES(?,'core','Срок личной задачи',?,?,?,?,?)", key, due.UTC().Format(time.RFC3339), remind.UTC().Format(time.RFC3339), "tasks:personal~edit:"+t.ID, now, now)
	return e
}

func personalTaskResult(n int64, err error) error {
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrPersonalTaskChanged
	}
	return nil
}

type PersonalProject struct {
	CustomFields                                                         string // JSON array. Empty input to SaveProject preserves existing fields.
	MeetingColor                                                         string
	ID, Name, Code, Goal, Details, Owner, Lead, Members, Deadline, Phase string
	Version                                                              int64
}

func (s *Store) CreatePersonalProject(id, name string) error {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 80 {
		return errors.New("Укажите название проекта от 1 до 80 символов.")
	}
	res, err := s.db.Exec("INSERT INTO personal_projects(id,name) VALUES(?,?) ON CONFLICT DO NOTHING", id, name)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n > 0 {
		return err
	}
	var old string
	if err := s.db.QueryRow("SELECT name FROM personal_projects WHERE id=?", id).Scan(&old); err == nil && old == name {
		return nil
	}
	return errors.New("Проект с таким названием уже есть. Выберите другое название.")
}

func (s *Store) PersonalProjects() ([]PersonalProject, error) {
	rows, err := s.db.Query("SELECT id,name,code,goal,details,owner,lead,members,deadline,phase,version,meeting_color,custom_fields FROM personal_projects ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []PersonalProject
	for rows.Next() {
		var p PersonalProject
		if err := rows.Scan(&p.ID, &p.Name, &p.Code, &p.Goal, &p.Details, &p.Owner, &p.Lead, &p.Members, &p.Deadline, &p.Phase, &p.Version, &p.MeetingColor, &p.CustomFields); err != nil {
			return nil, err
		}
		list = append(list, p)
	}
	return list, rows.Err()
}
