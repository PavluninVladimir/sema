package store

// Фильтр до LIMIT, иначе почтовая история может вытеснить все запросы.
// Соответствует группам NotifySourceGroup, в том числе напоминаниям ядра.
const deskAlertSource = `source <> 'mail' AND key NOT GLOB 'server:*' AND (source='core' OR key NOT GLOB 'reminder:*')`
const deskAlertOpen = deskAlertSource + ` AND state='open' AND level<>'ok'`
const deskAlertClosed = deskAlertSource + ` AND state IN ('done','dismissed')`

func (s *Store) DeskAlerts(open bool, limit int) ([]*Notification, error) {
	clause := deskAlertClosed + " ORDER BY updated DESC,id DESC"
	if open {
		clause = deskAlertOpen + " ORDER BY CASE level WHEN 'alert' THEN 3 WHEN 'warn' THEN 2 ELSE 1 END DESC,updated DESC,id DESC"
	}
	return s.notificationsQuery("SELECT "+notifCols+" FROM notifications WHERE "+clause+" LIMIT ?", limit)
}
func (s *Store) DeskOpenAlertCount() (int, error) {
	var n int
	err := s.db.QueryRow("SELECT COUNT(*) FROM notifications WHERE " + deskAlertOpen).Scan(&n)
	return n, err
}

func (s *Store) DeskClosedCount() int {
	var n int
	_ = s.db.QueryRow("SELECT COUNT(*) FROM notifications WHERE " + deskAlertClosed).Scan(&n)
	return n
}
func (s *Store) DeskAlertSummary(all bool) (int, int64, string) {
	clause := deskAlertOpen + ` AND COALESCE(julianday(remind_at),0)<=julianday('now')`
	if !all {
		clause += ` AND (kind='decide' OR (kind='do' AND COALESCE(julianday(due),0)<=julianday('now')))`
	}
	var n, rank int
	var id int64
	// Системный сигнал, будильник и Web Push уже имеют собственный канал.
	// Они остаются в счётчике, но не вызывают второй общий баннер Desk.
	_ = s.db.QueryRow(`SELECT count(*),coalesce(max(id) FILTER (WHERE key NOT GLOB 'task-signal:*'),0),coalesce(max(CASE level WHEN 'alert' THEN 3 WHEN 'warn' THEN 2 ELSE 1 END),0) FROM notifications WHERE `+clause).Scan(&n, &id, &rank)
	return n, id, []string{"", "info", "warn", "alert"}[rank]
}
