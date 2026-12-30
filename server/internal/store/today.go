package store

import "time"

// DayTask содержит только поля сводки, без комментариев, чек-листов и тел страниц.
type DayTask struct {
	PersonalTask
	Pages   []WikiPage
	Signals []int64
}

// DayTasks читает выбранный день одним снимком. UNION ALL не перемножает
// несколько сигналов одной задачи на число связанных с ней страниц.
func (s *Store) DayTasks(from time.Time) ([]DayTask, error) {
	rows, err := s.db.Query(`
 WITH signals AS (SELECT task,at FROM personal_signals WHERE at>=? AND at<?),
 selected AS (
   SELECT id,title,due,project,done,cancelled,version,number
   FROM personal_tasks JOIN work_numbers ON task=id
   WHERE due=? OR id IN (SELECT task FROM signals)
 ), related AS (
   SELECT task,at,'' AS page,'' AS name FROM signals
   UNION ALL
   SELECT l.task,0,p.id,p.title FROM selected t
   JOIN work_links l ON l.task=t.id JOIN wiki_pages p ON l.page=p.id
 )
 SELECT t.id,t.title,t.due,t.project,t.done,t.cancelled,t.version,COALESCE(r.at,0),COALESCE(r.page,''),COALESCE(r.name,'')
 FROM selected t LEFT JOIN related r ON r.task=t.id
 ORDER BY t.done,t.due='',t.due,t.number DESC,t.id,r.at,r.name,r.page`,
		from.Unix(), from.AddDate(0, 0, 1).Unix(), from.Format(time.DateOnly))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var tasks []DayTask
	for rows.Next() {
		var t PersonalTask
		var at int64
		var p WikiPage
		if err := rows.Scan(&t.ID, &t.Title, &t.Due, &t.Project, &t.Done, &t.Cancelled, &t.Version, &at, &p.ID, &p.Title); err != nil {
			return nil, err
		}
		if len(tasks) == 0 || tasks[len(tasks)-1].ID != t.ID {
			tasks = append(tasks, DayTask{PersonalTask: t})
		}
		item := &tasks[len(tasks)-1]
		if at != 0 {
			item.Signals = append(item.Signals, at)
		}
		if p.ID != "" {
			item.Pages = append(item.Pages, p)
		}
	}
	return tasks, rows.Err()
}
