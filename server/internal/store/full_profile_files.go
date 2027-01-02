package store

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/PavluninVladimir/sema/server/internal/storage"
)

// Запас под base64, метаданные и служебные поля пакета.
const fullProfileFileBytes = 22 << 20

type fullProfileFileMail struct {
	Account  string `json:"account,omitempty"`
	Identity string `json:"identity,omitempty"`
	Message  string `json:"message"`
}

type fullProfileFile struct {
	Filename  string                `json:"filename"`
	MIME      string                `json:"mime"`
	Size      int64                 `json:"size"`
	Extracted string                `json:"extracted,omitempty"`
	Kind      string                `json:"kind"`
	Vendor    string                `json:"vendor,omitempty"`
	Amount    float64               `json:"amount,omitempty"`
	Currency  string                `json:"currency,omitempty"`
	Summary   string                `json:"summary,omitempty"`
	DocDate   string                `json:"doc_date,omitempty"`
	DueDate   string                `json:"due_date,omitempty"`
	ToPay     bool                  `json:"to_pay,omitempty"`
	Mail      []fullProfileFileMail `json:"mail,omitempty"`
	Data      []byte                `json:"data,omitempty"`
}

func fullProfileFileKey(sha string) bool {
	_, err := hex.DecodeString(sha)
	return len(sha) == 64 && sha == strings.ToLower(sha) && err == nil
}

func profileFileRoot(roots []string) string {
	if len(roots) == 0 {
		return ""
	}
	return roots[0]
}

func readProfileFiles(tx *sql.Tx, snapshot FullProfileSnapshot, name, directory string, withData bool) error {
	if directory == "" {
		return nil
	}
	q := `SELECT id,sha256,filename,mime,size,extracted,kind,vendor,amount,currency,summary,doc_date,due_date,to_pay,path
		FROM attachments WHERE sha256<>''`
	var args []any
	if name != "" {
		q += " AND sha256=?"
		args = append(args, strings.TrimPrefix(name, "file/"))
	}
	rows, err := tx.Query(q+" ORDER BY id", args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var sha, path string
		var file fullProfileFile
		if err := rows.Scan(&id, &sha, &file.Filename, &file.MIME, &file.Size, &file.Extracted, &file.Kind, &file.Vendor,
			&file.Amount, &file.Currency, &file.Summary, &file.DocDate, &file.DueDate, &file.ToPay, &path); err != nil {
			return err
		}
		if !fullProfileFileKey(sha) {
			return errors.New("повреждена контрольная сумма файла профиля")
		}
		if file.Mail, err = profileFileMail(tx, id); err != nil {
			return err
		}
		key := "file/" + sha
		if _, exists := snapshot.Groups[key]; exists {
			return errors.New("несколько записей одного файла профиля")
		}
		if withData {
			if file.Data, err = readProfileFile(directory, sha, path, file.Size); err != nil {
				return err
			}
		}
		if err := putProfileGroup(snapshot, key, file); err != nil {
			return err
		}
	}
	return rows.Err()
}

func profileFileMail(tx *sql.Tx, id int64) ([]fullProfileFileMail, error) {
	rows, err := tx.Query(`WITH linked(account,message) AS (
		SELECT m.account,m.message_id FROM messages m JOIN attachments a ON a.message_id=m.id WHERE a.id=?
		UNION SELECT m.account,m.message_id FROM messages m JOIN file_sources f
		ON CAST(m.id AS TEXT)=f.ref AND (m.account=f.account OR f.account='')
		WHERE f.file_id=? AND f.kind='mail'
	), portable AS (
		SELECT linked.*, COALESCE((SELECT c.identity FROM mail_control c JOIN federation_nodes n ON n.id=c.peer AND n.token=c.binding
		WHERE c.account=linked.account AND n.revoked=0 AND n.local_ok=1 AND n.remote_ok=1 ORDER BY c.peer LIMIT 1),'') AS identity
		FROM linked
	)
	SELECT DISTINCT CASE WHEN identity='' THEN account ELSE '' END, identity, message FROM portable ORDER BY 1,2,3`, id, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []fullProfileFileMail
	for rows.Next() {
		var mail fullProfileFileMail
		if err := rows.Scan(&mail.Account, &mail.Identity, &mail.Message); err != nil {
			return nil, err
		}
		out = append(out, mail)
	}
	return out, rows.Err()
}

func readProfileFile(directory, sha, path string, size int64) ([]byte, error) {
	if size <= 0 || size > fullProfileFileBytes {
		return nil, errors.New("файл профиля превышает предел передачи или пуст")
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, errors.New("локальное хранилище файлов профиля недоступно")
	}
	defer root.Close()
	key := filepath.FromSlash(storage.Key(sha))
	file, err := root.Open(key)
	if err != nil && path != "" {
		dir, dirErr := filepath.Abs(directory)
		absolute, pathErr := filepath.Abs(path)
		if dirErr == nil && pathErr == nil {
			if rel, relErr := filepath.Rel(dir, absolute); relErr == nil && filepath.IsLocal(rel) {
				file, err = root.Open(rel)
			}
		}
	}
	if err != nil {
		return nil, errors.New("локальная копия файла профиля недоступна")
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("запись профиля не указывает на обычный файл")
	}
	data, err := io.ReadAll(io.LimitReader(file, size+1))
	if err != nil || int64(len(data)) != size || storage.SHA256(data) != sha {
		return nil, errors.New("содержимое файла профиля изменилось")
	}
	return data, nil
}

func saveProfileFile(directory, sha string, data []byte) (string, error) {
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return "", errors.New("не удалось открыть хранилище файлов профиля")
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return "", errors.New("не удалось открыть хранилище файлов профиля")
	}
	defer root.Close()
	key := filepath.FromSlash(storage.Key(sha))
	if err := root.MkdirAll(filepath.Dir(key), 0o700); err != nil {
		return "", errors.New("не удалось подготовить каталог файлов профиля")
	}
	// Временное имя в пределах того же os.Root гарантирует, что путь из
	// базы и ссылки на файлы за пределами хранилища не используются для записи.
	temp := key + "." + rand.Text()
	f, err := root.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", errors.New("не удалось подготовить файл профиля")
	}
	defer root.Remove(temp)
	_, writeErr := f.Write(data)
	syncErr := f.Sync()
	closeErr := f.Close()
	if writeErr != nil || syncErr != nil || closeErr != nil {
		return "", errors.New("не удалось сохранить файл профиля")
	}
	if err := root.Link(temp, key); err != nil {
		if _, readErr := readProfileFile(directory, sha, "", int64(len(data))); readErr != nil {
			return "", errors.New("место хранения файла профиля занято")
		}
	}
	return filepath.Join(directory, key), nil
}

func applyProfileFile(tx *sql.Tx, key string, raw json.RawMessage, directory string) error {
	if directory == "" || !fullProfileFileKey(key) {
		return errors.New("файл вне состава профиля")
	}
	var id int64
	err := tx.QueryRow("SELECT id FROM attachments WHERE sha256=?", key).Scan(&id)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if string(raw) == "null" {
		if id == 0 {
			return nil
		}
		for _, q := range []string{
			"DELETE FROM att_embeddings WHERE attachment_id=?",
			"DELETE FROM file_sources WHERE file_id=?",
			"DELETE FROM file_codes WHERE file_id=?",
			"DELETE FROM attachments WHERE id=?",
		} {
			if _, err := tx.Exec(q, id); err != nil {
				return err
			}
		}
		return nil
	}
	var file fullProfileFile
	if json.Unmarshal(raw, &file) != nil || file.Filename == "" || file.Size <= 0 ||
		file.Size > fullProfileFileBytes || int64(len(file.Data)) != file.Size || storage.SHA256(file.Data) != key {
		return errors.New("недопустимое содержимое файла профиля")
	}
	messages := make([]int64, len(file.Mail))
	accounts := make([]string, len(file.Mail))
	for i, mail := range file.Mail {
		q := "SELECT COUNT(*),COALESCE(MIN(id),0),COALESCE(MIN(account),'') FROM messages WHERE message_id=? AND status<>?"
		args := []any{mail.Message, StatusPurged}
		if mail.Identity == "" {
			q += " AND account=?"
			args = append(args, mail.Account)
		} else {
			q += ` AND EXISTS (SELECT 1 FROM mail_control c JOIN federation_nodes n ON n.id=c.peer AND n.token=c.binding
				WHERE c.account=messages.account AND c.identity=? AND n.revoked=0 AND n.local_ok=1 AND n.remote_ok=1)`
			args = append(args, mail.Identity)
		}
		var count int
		if err := tx.QueryRow(q, args...).Scan(&count, &messages[i], &accounts[i]); err != nil || count != 1 {
			return errors.New("нужно дождаться однозначной копии письма для вложения")
		}
	}
	path, err := saveProfileFile(directory, key, file.Data)
	if err != nil {
		return err
	}
	var messageID int64
	if len(messages) > 0 {
		messageID = messages[0]
	}
	args := []any{messageID, file.Filename, file.MIME, file.Size, path, file.Extracted, file.Kind, file.Vendor, file.Amount, file.Currency,
		file.Summary, file.DocDate, file.DueDate, file.ToPay, storage.Key(key)}
	if id == 0 {
		result, err := tx.Exec(`INSERT INTO attachments(message_id,filename,mime,size,path,extracted,kind,vendor,amount,currency,summary,
			doc_date,due_date,to_pay,key,sha256) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, append(args, key)...)
		if err != nil {
			return fmt.Errorf("%w (файл)", ErrFullProfileConflict)
		}
		id, err = result.LastInsertId()
		if err != nil {
			return err
		}
	} else if _, err := tx.Exec(`UPDATE attachments SET message_id=?,filename=?,mime=?,size=?,path=?,extracted=?,kind=?,vendor=?,
		amount=?,currency=?,summary=?,doc_date=?,due_date=?,to_pay=?,key=? WHERE id=?`, append(args, id)...); err != nil {
		return fmt.Errorf("%w (файл)", ErrFullProfileConflict)
	}
	if _, err := tx.Exec("DELETE FROM file_sources WHERE file_id=? AND kind='mail'", id); err != nil {
		return err
	}
	for i, messageID := range messages {
		if _, err := tx.Exec(`INSERT INTO file_sources(file_id,kind,ref,account,added) VALUES(?, 'mail', ?, ?, CURRENT_TIMESTAMP)`,
			id, fmt.Sprint(messageID), accounts[i]); err != nil {
			return err
		}
	}
	if len(messages) == 0 {
		_, err = tx.Exec(`INSERT INTO file_sources(file_id,kind,added) SELECT ?, 'upload', CURRENT_TIMESTAMP
			WHERE NOT EXISTS (SELECT 1 FROM file_sources WHERE file_id=?)`, id, id)
	}
	return err
}
