package store

import (
	"database/sql"
	"errors"
	"time"
)

// Отдельная связь сохраняет формат обычных сигналов и их выдачи Desk.
// При полном обновлении календаря записи временно скрываются, а при
// привязке список задач пересоздаётся. Сверяемся только с итогом транзакции.
const meetingSignalSchema = `
CREATE TABLE IF NOT EXISTS meeting_signals (
 signal INTEGER PRIMARY KEY, event TEXT NOT NULL, minutes INTEGER NOT NULL CHECK(minutes BETWEEN 0 AND 10080)
);
CREATE INDEX IF NOT EXISTS meeting_signals_event ON meeting_signals(event);
CREATE TRIGGER IF NOT EXISTS meeting_signal_removed AFTER DELETE ON personal_signals BEGIN
 DELETE FROM meeting_signals WHERE signal=old.id;
END;
CREATE TRIGGER IF NOT EXISTS meeting_signal_event_deleted AFTER DELETE ON calendar_events BEGIN
 DELETE FROM personal_signals WHERE id IN (SELECT signal FROM meeting_signals WHERE event=old.id);
END;
CREATE VIEW IF NOT EXISTS signal_meetings AS
 SELECT l.task, e.id AS event, b.title, unixepoch(e.start_at) AS starts
 FROM meeting_tasks l JOIN meeting_bindings b USING(source,event)
 JOIN calendar_events e ON e.id=l.event AND e.calendar=l.source
 WHERE b.cancelled=0 AND e.visible=1 AND e.date_only=0
 AND COALESCE(json_extract(CAST(e.content AS TEXT),'$.InviteStatus'),'')<>'Cancelled'
 AND COALESCE(json_extract(CAST(e.content AS TEXT),'$.ReservationKey'),'')='';
`

type SignalMeeting struct {
	ID, Title string
	Starts    int64
}

func (s *Store) SignalMeetings(task string) ([]SignalMeeting, error) {
	rows, err := s.db.Query("SELECT event,title,starts FROM signal_meetings WHERE task=? AND starts>? ORDER BY starts,event", task, time.Now().Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SignalMeeting
	for rows.Next() {
		var m SignalMeeting
		if err := rows.Scan(&m.ID, &m.Title, &m.Starts); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func meetingSignalAt(tx *sql.Tx, task string, a *PersonalSignal) (int64, error) {
	if a.Minutes < 0 || a.Minutes > 10080 {
		return 0, errors.New("Укажите от 0 до 10 080 минут до начала встречи.")
	}
	var starts int64
	err := tx.QueryRow("SELECT starts FROM signal_meetings WHERE task=? AND event=?", task, a.Event).Scan(&starts)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, errors.New("Встреча уже недоступна или не связана с этой задачей.")
	}
	return starts - a.Minutes*60, err
}

func syncMeetingSignals(tx *sql.Tx) (bool, error) {
	// Удаляем потерявшие связь сигналы, включая ещё открытые уведомления.
	removed, err := tx.Exec(`DELETE FROM personal_signals WHERE id IN (
 SELECT m.signal FROM meeting_signals m JOIN personal_signals p ON p.id=m.signal
 LEFT JOIN signal_meetings e ON e.event=m.event AND e.task=p.task
 WHERE e.starts IS NULL OR e.starts<=m.minutes*60)`)
	if err != nil {
		return false, err
	}
	// Сработавший будильник остаётся на своей пятиминутной сетке.
	moved, err := tx.Exec(`UPDATE personal_signals AS p SET at=e.starts-m.minutes*60
 FROM meeting_signals m JOIN signal_meetings e ON e.event=m.event
 WHERE p.id=m.signal AND p.task=e.task AND p.fired=0 AND p.at<>e.starts-m.minutes*60`)
	if err != nil {
		return false, err
	}
	n, _ := removed.RowsAffected()
	k, _ := moved.RowsAffected()
	return n+k > 0, nil
}
