package store

import (
	"database/sql"
	"errors"
	"mime"
	"path/filepath"
	"sort"
	"strings"
)

type ProjectFormatCount struct {
	Format string
	Count  int
}

type ProjectOverviewCounts struct {
	Tasks, Documents, WikiPages int
	Formats                     []ProjectFormatCount
}

// ProjectCounts reads project-owned rows in one snapshot. Attachments linked
// from several sources are counted once through project_files.
func (s *Store) ProjectCounts(project string) (ProjectOverviewCounts, error) {
	var out ProjectOverviewCounts
	if project == "" {
		return out, ErrWorkAccess
	}
	tx, err := s.db.Begin()
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	err = tx.QueryRow(`SELECT
 (SELECT count(*) FROM personal_tasks t WHERE t.project=p.id),
 (SELECT count(*) FROM wiki_pages w WHERE w.project=p.id)
 FROM personal_projects p WHERE p.id=?`, project).Scan(&out.Tasks, &out.WikiPages)
	if errors.Is(err, sql.ErrNoRows) {
		return out, ErrWorkAccess
	}
	if err != nil {
		return out, err
	}
	rows, err := tx.Query(`SELECT a.filename, a.mime FROM project_files f
 JOIN attachments a ON a.id=f.file_id WHERE f.project=?`, project)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	formats := make(map[string]int)
	for rows.Next() {
		var name, contentType string
		if err := rows.Scan(&name, &contentType); err != nil {
			return out, err
		}
		formats[projectDocumentFormat(name, contentType)]++
		out.Documents++
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	for format, count := range formats {
		out.Formats = append(out.Formats, ProjectFormatCount{Format: format, Count: count})
	}
	sort.Slice(out.Formats, func(i, j int) bool { return out.Formats[i].Format < out.Formats[j].Format })
	return out, nil
}

func projectDocumentFormat(name, contentType string) string {
	name = filepath.Base(strings.TrimSpace(name))
	if extension := filepath.Ext(name); extension != name && len(extension) > 1 {
		return strings.ToUpper(extension[1:])
	}
	media, _, _ := mime.ParseMediaType(contentType)
	switch media {
	case "application/pdf":
		return "PDF"
	case "application/msword":
		return "DOC"
	case "application/vnd.openxmlformats-officedocument.wordprocessingml.document":
		return "DOCX"
	case "application/vnd.ms-excel":
		return "XLS"
	case "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":
		return "XLSX"
	case "application/vnd.ms-powerpoint":
		return "PPT"
	case "application/vnd.openxmlformats-officedocument.presentationml.presentation":
		return "PPTX"
	case "application/vnd.oasis.opendocument.text":
		return "ODT"
	case "application/vnd.oasis.opendocument.spreadsheet":
		return "ODS"
	case "", "application/octet-stream":
		return "Без формата"
	}
	if primary, subtype, ok := strings.Cut(media, "/"); ok && (primary == "text" || primary == "image" || primary == "audio" || primary == "video") {
		if media == "text/plain" {
			return "TXT"
		}
		return strings.ToUpper(subtype)
	}
	return media
}
