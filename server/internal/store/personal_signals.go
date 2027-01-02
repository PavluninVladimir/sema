package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Сигналы принадлежат профилю. Они никогда не попадают в очередь исполнения задач.
type PersonalSignal struct {
	ID      int64
	Task    string
	At      int64
	Zone    string
	Mode    string
	Device  int64
	Fired   int64
	Event   string
	Minutes int64
}

func (s *Store) migrateSignals() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS personal_signals(
 id INTEGER PRIMARY KEY AUTOINCREMENT, task TEXT NOT NULL, at INTEGER NOT NULL,
 zone TEXT NOT NULL, mode TEXT NOT NULL, device INTEGER NOT NULL, fired INTEGER NOT NULL DEFAULT 0);
CREATE INDEX IF NOT EXISTS personal_signal_next ON personal_signals(at) WHERE at>0;
CREATE INDEX IF NOT EXISTS personal_signal_task ON personal_signals(task);
CREATE TRIGGER IF NOT EXISTS signal_done AFTER UPDATE OF done ON personal_tasks WHEN NEW.done=1 BEGIN
 DELETE FROM personal_signals WHERE task=NEW.id;
END;
CREATE TRIGGER IF NOT EXISTS signal_removed AFTER DELETE ON personal_tasks BEGIN
 DELETE FROM personal_signals WHERE task=OLD.id;
END;
CREATE TRIGGER IF NOT EXISTS signal_close AFTER DELETE ON personal_signals BEGIN
 UPDATE notifications SET state='done',updated=strftime('%Y-%m-%dT%H:%M:%SZ','now') WHERE key='task-signal:'||OLD.id AND state='open';
END;
CREATE TRIGGER IF NOT EXISTS signal_decided AFTER UPDATE OF state ON notifications
WHEN OLD.state='open' AND NEW.state IN ('done','dismissed') AND OLD.key LIKE 'task-signal:%' BEGIN
 DELETE FROM personal_signals WHERE id=CAST(substr(OLD.key,13) AS INTEGER) AND fired>0;
END;` + meetingSignalSchema)
	return err
}

func addSignal(tx *sql.Tx, t PersonalTask) error {
	a := t.NewSignal
	if a == nil {
		return nil
	}
	at := a.At
	if a.Event != "" {
		var err error
		at, err = meetingSignalAt(tx, t.ID, a)
		if err != nil {
			return err
		}
	}
	if t.Done || at <= time.Now().Unix() {
		return errors.New("Выберите будущее время для открытой задачи.")
	}
	if a.Mode != "alarm" && a.Mode != "system" && a.Mode != "push" {
		return errors.New("Выберите вид сигнала.")
	}
	if _, err := time.LoadLocation(a.Zone); err != nil {
		return err
	}
	if a.Device < 0 || a.Device != 0 && a.Mode != "push" {
		return errors.New("Проверьте устройство.")
	}
	// Повтор отправки той же формы не создаёт второе напоминание.
	res, err := tx.Exec(`INSERT INTO personal_signals(task,at,zone,mode,device)
 SELECT ?,?,?,?,? WHERE NOT EXISTS (SELECT 1 FROM personal_signals p LEFT JOIN meeting_signals m ON p.id=m.signal
 WHERE p.task=? AND p.at=? AND p.mode=? AND p.device=? AND COALESCE(m.event,'')=?)`,
		t.ID, at, a.Zone, a.Mode, a.Device, t.ID, at, a.Mode, a.Device, a.Event)
	if err != nil || a.Event == "" {
		return err
	}
	if count, err := res.RowsAffected(); err != nil || count == 0 {
		return err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return err
	}
	_, err = tx.Exec("INSERT INTO meeting_signals(signal,event,minutes) VALUES(?,?,?)", id, a.Event, a.Minutes)
	return err
}

func (s *Store) PersonalSignals() (map[string][]PersonalSignal, error) {
	rows, err := s.db.Query("SELECT id,task,at,zone,mode,device,fired,COALESCE(m.event,''),COALESCE(m.minutes,0) FROM personal_signals p LEFT JOIN meeting_signals m ON p.id=m.signal ORDER BY fired>0 DESC,at,id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[string][]PersonalSignal{}
	for rows.Next() {
		var a PersonalSignal
		if err := rows.Scan(&a.ID, &a.Task, &a.At, &a.Zone, &a.Mode, &a.Device, &a.Fired, &a.Event, &a.Minutes); err != nil {
			return nil, err
		}
		result[a.Task] = append(result[a.Task], a)
	}
	return result, rows.Err()
}

func (s *Store) SettleSignal(id int64, until int64) error {
	err := s.workTx(func(tx *sql.Tx) error { return settleSignalTx(tx, id, until) })
	if err == nil {
		s.signalChanged()
		s.touch(ScreenNotifications)
	}
	return err
}

// Переход из списка задач и кнопка «Позже» у уведомления должны менять
// один таймер. Закрываем старое уведомление после сброса fired, иначе
// триггер подтверждения удалит перенесённый сигнал.
func settleSignalTx(tx *sql.Tx, id, until int64) error {
	var res sql.Result
	var err error
	if until == 0 {
		res, err = tx.Exec("DELETE FROM personal_signals WHERE id=?", id)
	} else {
		res, err = tx.Exec("UPDATE personal_signals SET at=?,fired=0 WHERE id=? AND fired>0", until, id)
	}
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return ErrPersonalTaskChanged
	}
	if until != 0 {
		if _, err = tx.Exec("DELETE FROM meeting_signals WHERE signal=?", id); err != nil {
			return err
		}
	}
	_, err = tx.Exec("UPDATE notifications SET state='done',updated=? WHERE key=? AND state='open'", time.Now().UTC().Format(time.RFC3339), fmt.Sprintf("task-signal:%d", id))
	return err
}
func (s *Store) signalChanged() {
	s.touch(ScreenTasks, "tasks:personal")
	select {
	case s.signalWake <- struct{}{}:
	default:
	}
}
func (s *Store) SignalChanges() <-chan struct{} { return s.signalWake }
func (s *Store) NextSignal(ctx context.Context) (int64, error) {
	var at int64
	err := s.db.QueryRowContext(ctx, "SELECT COALESCE(min(at),0) FROM personal_signals WHERE at>0").Scan(&at)
	return at, err
}

// Перенос повтора и запись в центр уведомлений фиксируются одной транзакцией.
func (s *Store) FireSignal(now time.Time) (PersonalSignal, *Notification, error) {
	var a PersonalSignal
	var n *Notification
	err := s.workTx(func(tx *sql.Tx) error {
		err := tx.QueryRow(`UPDATE personal_signals SET fired=?,at=CASE WHEN mode='alarm' THEN ? ELSE 0 END
 WHERE id=(SELECT id FROM personal_signals WHERE at>0 AND at<=? ORDER BY at,id LIMIT 1)
 RETURNING id,task,at,zone,mode,device,fired`, now.Unix(), now.Add(5*time.Minute).Unix(), now.Unix()).Scan(&a.ID, &a.Task, &a.At, &a.Zone, &a.Mode, &a.Device, &a.Fired)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		key := fmt.Sprintf("task-signal:%d", a.ID)
		at := now.UTC().Format(time.RFC3339)
		if _, err = tx.Exec("UPDATE notifications SET state='replaced',updated=? WHERE key=? AND state='open'", at, key); err != nil {
			return err
		}
		title, level := "Напоминание о личной задаче", "warn"
		if a.Mode == "alarm" {
			title, level = "Будильник личной задачи", "alert"
		}
		ref := fmt.Sprintf("task-signal:%s:%d", a.Mode, a.Device)
		n, err = scanNotification(tx.QueryRow(`INSERT INTO notifications(key,source,title,level,summary,ref,created,updated,actions)
 VALUES(?,'core',?,?,'Откройте список задач Сёмы.',?,?,?, '[{"label":"К задачам","kind":"goto","screen":"tasks:personal"},{"label":"Подтвердить","kind":"done"}]') RETURNING `+notifCols, key, title, level, ref, at, at))
		return err
	})
	if err != nil {
		return a, nil, err
	}
	if n != nil {
		s.touch(ScreenNotifications)
		s.touch(ScreenTasks, "tasks:personal")
	}
	return a, n, nil
}

// DeskSignals отдаёт только время и непрозрачный номер, без содержания задачи.
// Пустой список снимает прежние запросы. Отсутствие поля ничего не меняет.
func (s *Store) DeskSignals() ([][3]int64, error) {
	rows, err := s.db.Query("SELECT id,at,mode='alarm' FROM personal_signals WHERE at>0 AND mode IN ('system','alarm') ORDER BY at,id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := make([][3]int64, 0)
	for rows.Next() {
		var a [3]int64
		if err := rows.Scan(&a[0], &a[1], &a[2]); err != nil {
			return nil, err
		}
		list = append(list, a)
	}
	return list, rows.Err()
}
