package api

// Federal five-day workweek. Only apply documented years.
// https://www.consultant.ru/document/cons_doc_LAW_515170/
// https://www.consultant.ru/document/cons_doc_LAW_544706/
func markProductionDays(grid *Component, year int) {
	var extra []string
	switch year {
	case 2026:
		extra = []string{"01-09", "01-10", "01-11", "03-09", "05-11"}
		grid.Caption = "1–11 янв. · 23 февр. · 9 мар. · 1 и 11 мая · 12 июн. · 4 нояб. · 31 дек."
	case 2027:
		extra = []string{"01-09", "01-10", "02-22", "05-03", "05-10", "06-14", "11-05"}
		grid.Caption = "1–10 янв. · 22–23 февр. · 8 мар. · 3 и 10 мая · 14 июн. · 4–5 нояб. · 31 дек. Рабочая суббота — 20 февраля."
	default:
		return
	}
	holidays := map[string]bool{}
	for _, v := range append(extra, "01-01", "01-02", "01-03", "01-04", "01-05", "01-06", "01-07", "01-08", "02-23", "03-08", "05-01", "05-09", "06-12", "11-04", "12-31") {
		holidays[v] = true
	}
	for _, month := range grid.Children {
		for j := range month.Children {
			d := &month.Children[j]
			if len(d.ID) != 10 {
				continue
			}
			if holidays[d.ID[5:]] {
				d.Level = "holiday"
			} else if d.ID == "2027-02-20" {
				d.Level = "workday"
			}
		}
	}
}
