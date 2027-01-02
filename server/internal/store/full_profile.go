package store

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/PavluninVladimir/sema/server/internal/secret"
)

var ErrFullProfileConflict = errors.New("данные профиля изменились на обеих сторонах")

// FullProfileSnapshot содержит пользовательские записи для подтверждённой пары.
// Полученный снимок может содержать открытые значения переносимых секретов.
type FullProfileSnapshot struct {
	Groups map[string]json.RawMessage `json:"groups"`
}

var fullProfileDeleted = json.RawMessage("null")

func fullProfileRevision(raw json.RawMessage) string {
	if len(raw) == 0 || bytes.Equal(raw, fullProfileDeleted) {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func profileGroupRevision(name string, raw json.RawMessage) string {
	if strings.HasPrefix(name, "file/") && len(raw) != 0 && !bytes.Equal(raw, fullProfileDeleted) {
		var file fullProfileFile
		if json.Unmarshal(raw, &file) == nil {
			file.Data = nil
			if manifest, err := json.Marshal(file); err == nil {
				return fullProfileRevision(manifest)
			}
		}
	}
	return fullProfileRevision(raw)
}

func (snapshot FullProfileSnapshot) Revisions() map[string]string {
	revisions := make(map[string]string, len(snapshot.Groups))
	for name, payload := range snapshot.Groups {
		if revision := profileGroupRevision(name, payload); revision != "" {
			revisions[name] = revision
		}
	}
	return revisions
}

// Delta строится из полного снимка. null означает удаление известной записи.
func (snapshot FullProfileSnapshot) Delta(base map[string]string) FullProfileSnapshot {
	delta := FullProfileSnapshot{Groups: make(map[string]json.RawMessage)}
	for name, payload := range snapshot.Groups {
		if profileGroupRevision(name, payload) != base[name] {
			delta.Groups[name] = payload
		}
	}
	for name := range base {
		if _, ok := snapshot.Groups[name]; !ok {
			delta.Groups[name] = fullProfileDeleted
		}
	}
	return delta
}

type profileTable struct {
	name    string
	columns string
	where   string
	order   string
}

type profileRows [][]any
type profileBatch []profileRows

// Связанные записи используют одну ревизию. Локальные числовые идентификаторы
// нельзя независимо вклеивать из разных баз: ссылки могут указывать на чужие записи.
var fullProfileBatches = map[string][]profileTable{
	"chats": {
		{"chats", "id,title,CAST(created_at AS TEXT) AS created_at,model,effort,parent_id,kind,anchor_msg_id,topic_id", "", "id"},
		{"chat_msgs", "id,chat_id,role,content,CAST(created_at AS TEXT) AS created_at,author,ext_ref", "", "id"},
	},
	"memory": {
		{"memory_sessions", "id,0 AS consumer_id,agent,model,started,ended,summary,crystal", "", "id"},
		{"memories", "id,kind,area,text,status,session_id,agent,model,created,supersedes,confirmed,weight,sources,expires,graphed,replaced,reviewed", "", "id"},
		{"memory_places", "memory_id,repo,dir,file,symbol,line,added,source,doubtful,checked", "", "memory_id,repo,dir,file,symbol"},
		{"memory_nodes", "id,type,name,area,name_key", "", "id"},
		{"memory_edges", "id,from_id,to_id,relation,memory_id", "", "id"},
	},
	"memory-types": {
		{"memory_types", "kind,name,title", "", "kind,name"},
	},
}

var fullProfileRecords = map[string]profileTable{
	"calendar":    {"calendar_events", "id,calendar,remote_id,invite_uid,revision,date_only,start_at,end_at,CAST(content AS TEXT) AS content,visible", "", "id"},
	"memory-area": {"memory_areas", "name,title,ttl_days,forget,created", "", "name"},
	"draft":       {"mail_drafts", "id,account,subject,CAST(payload AS TEXT) AS payload,revision,state,message_id,copy_state,detail,updated_at", "state='editing'", "id"},
	"setting":     {"settings", "key,value", "", "key"},
	"private":     {"secrets", "name,kind,value,public,note,created,created_by", "kind='desk-private' AND created_by='core' AND name NOT GLOB '" + projectMemoryVaultPrefix + "*'", "name"},
	"secret":      {"secrets", "name,kind,value,public,note,created,created_by", "created_by='human' AND kind IN ('token','password','other')", "name"},
}

func fullProfileSetting(key string) bool {
	switch key {
	case "menu.tabs", "ui.poll_s", "ui.poll_live_s", "ui.snapshot_days",
		"chats.nudge_after_min", "chats.nudge_max", "notify.counter_all", "notify.snooze",
		"push.ttl_min", "push.ttl_alert_min", "push.sticky_alert",
		"agenda.calendar", "agenda.timezone", "memory.limit_lessons", "memory.limit_facts",
		"memory.limit_episodes", "memory.lesson_threshold", "memory.observe_ttl_days",
		"memory.graph_depth", "memory.max_chars":
		return true
	}
	if strings.HasPrefix(key, calendarAccountPrefix) {
		switch suffix := key[strings.LastIndex(key, ".")+1:]; suffix {
		case "client_id", "client_secret", "refresh_token", "collections":
			digest := strings.TrimSuffix(strings.TrimPrefix(key, calendarAccountPrefix), "."+suffix)
			_, err := hex.DecodeString(digest)
			return len(digest) == 32 && err == nil
		}
	}
	return false
}

func fullProfileSecretSetting(key string) bool {
	return strings.HasPrefix(key, calendarAccountPrefix) &&
		(strings.HasSuffix(key, ".client_secret") || strings.HasSuffix(key, ".refresh_token"))
}

func fullProfileSecretName(name string) bool {
	// Зарезервированные пространства имён принадлежат подсистемам сервера.
	for _, prefix := range []string{"agent:", "agents:", "auth:", "federation:", "gateway:", "push:", "sema:", "ssh:", "vault:"} {
		if strings.HasPrefix(strings.ToLower(name), prefix) {
			return false
		}
	}
	return name != ""
}

func (s *Store) profileOpen(value string) (string, error) {
	if !secret.Encrypted(value) {
		return value, nil
	}
	if s.box != nil {
		if plain, err := s.box.Open(value); err == nil {
			return plain, nil
		}
	}
	return "", errors.New("не удалось открыть переносимый секрет профиля")
}

func (s *Store) profileSeal(value string) (string, error) {
	if secret.Encrypted(value) {
		return "", errors.New("в записи профиля ожидалось открытое значение секрета")
	}
	if value == "" {
		return "", nil
	}
	if s.box != nil {
		if sealed, err := s.box.Seal(value); err == nil {
			return sealed, nil
		}
	}
	return "", errors.New("не удалось зашифровать переносимый секрет профиля")
}

func readProfileRows(tx *sql.Tx, table profileTable, key ...string) (profileRows, error) {
	q := "SELECT " + table.columns + " FROM " + table.name
	where := table.where
	var args []any
	if len(key) != 0 {
		if where != "" {
			where += " AND "
		}
		where += table.order + "=?"
		args = append(args, key[0])
	}
	if where != "" {
		q += " WHERE " + where
	}
	rows, err := tx.Query(q+" ORDER BY "+table.order, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	width := len(strings.Split(table.columns, ","))
	var out profileRows
	for rows.Next() {
		row := make([]any, width)
		ptr := make([]any, width)
		for i := range ptr {
			ptr[i] = &row[i]
		}
		if err := rows.Scan(ptr...); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func putProfileGroup(snapshot FullProfileSnapshot, name string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return errors.New("не удалось подготовить запись профиля")
	}
	snapshot.Groups[name] = raw
	return nil
}

func (s *Store) readProfileGroups(tx *sql.Tx, selected string) (FullProfileSnapshot, error) {
	snapshot := FullProfileSnapshot{Groups: make(map[string]json.RawMessage)}
	for name, tables := range fullProfileBatches {
		if selected != "" && selected != name {
			continue
		}
		batch := make(profileBatch, len(tables))
		count := 0
		for i, table := range tables {
			rows, err := readProfileRows(tx, table)
			if err != nil {
				return FullProfileSnapshot{}, fmt.Errorf("чтение профиля (%s): %w", table.name, err)
			}
			batch[i] = rows
			count += len(rows)
		}
		// Единственный пустой штатный чат создаётся при запуске каждой копии.
		if count != 0 && !(name == "chats" && emptyProfileChat(batch)) {
			if err := putProfileGroup(snapshot, name, batch); err != nil {
				return FullProfileSnapshot{}, err
			}
		}
	}
	for kind, table := range fullProfileRecords {
		if selected != "" && !strings.HasPrefix(selected, kind+"/") {
			continue
		}
		var keys []string
		if selected != "" {
			keys = append(keys, strings.TrimPrefix(selected, kind+"/"))
		}
		rows, err := readProfileRows(tx, table, keys...)
		if err != nil {
			return FullProfileSnapshot{}, fmt.Errorf("чтение профиля (%s): %w", table.name, err)
		}
		for _, row := range rows {
			key, ok := row[0].(string)
			if !ok || key == "" || (selected != "" && selected != kind+"/"+key) || (kind == "setting" && !fullProfileSetting(key)) || (kind == "secret" && !fullProfileSecretName(key)) {
				continue
			}
			if kind == "private" || kind == "secret" || (kind == "setting" && fullProfileSecretSetting(key)) {
				index := 1
				if kind == "private" || kind == "secret" {
					index = 2
				}
				value, ok := row[index].(string)
				if !ok {
					return FullProfileSnapshot{}, errors.New("недопустимое значение секрета профиля")
				}
				plain, err := s.profileOpen(value)
				if err != nil {
					return FullProfileSnapshot{}, err
				}
				row[index] = plain
			}
			if err := putProfileGroup(snapshot, kind+"/"+key, row); err != nil {
				return FullProfileSnapshot{}, err
			}
		}
	}
	return snapshot, nil
}

func emptyProfileChat(batch profileBatch) bool {
	if len(batch[0]) != 1 || len(batch[1]) != 0 {
		return false
	}
	chat := batch[0][0]
	return chat[1] == "Сёма" && chat[3] == "" && chat[4] == "" &&
		chat[5] == int64(0) && chat[6] == ChatKindAssistant && chat[7] == int64(0) && chat[8] == int64(0)
}

func (s *Store) FullProfileSnapshot(fileRoot ...string) (FullProfileSnapshot, error) {
	return s.fullProfileRead("", profileFileRoot(fileRoot), true)
}

func (s *Store) FullProfileGroup(name string, fileRoot ...string) (FullProfileSnapshot, error) {
	return s.fullProfileRead(name, profileFileRoot(fileRoot), true)
}

func (s *Store) FullProfileRevisions(fileRoot ...string) (map[string]string, error) {
	snapshot, err := s.fullProfileRead("", profileFileRoot(fileRoot), false)
	return snapshot.Revisions(), err
}

func (s *Store) fullProfileRead(name, directory string, withFiles bool) (FullProfileSnapshot, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return FullProfileSnapshot{}, err
	}
	defer tx.Rollback()
	snapshot, err := s.readProfileGroups(tx, name)
	if err == nil && (name == "" || strings.HasPrefix(name, "file/")) {
		err = readProfileFiles(tx, snapshot, name, directory, withFiles)
	}
	return snapshot, err
}

func fullProfileColumns(table profileTable) []string {
	columns := strings.Split(table.columns, ",")
	for i, column := range columns {
		if index := strings.LastIndex(column, " AS "); index >= 0 {
			columns[i] = column[index+4:]
		}
	}
	return columns
}

func decodeProfileValue(raw json.RawMessage, value any) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if !json.Valid(raw) || decoder.Decode(value) != nil {
		return errors.New("повреждена запись профиля")
	}
	return nil
}

func insertProfileRow(tx *sql.Tx, table profileTable, row []any, update bool) error {
	columns := fullProfileColumns(table)
	if len(row) != len(columns) {
		return errors.New("несовместимая версия записи профиля")
	}
	for i, value := range row {
		switch value := value.(type) {
		case json.Number:
			n, err := value.Int64()
			if err == nil {
				row[i] = n
				continue
			}
			f, err := value.Float64()
			if err != nil {
				return errors.New("недопустимое число в записи профиля")
			}
			row[i] = f
		case string, nil:
		default:
			return errors.New("недопустимый формат поля профиля")
		}
	}
	q := "INSERT INTO " + table.name + "(" + strings.Join(columns, ",") + ") VALUES (?" + strings.Repeat(",?", len(columns)-1) + ")"
	if update {
		var fields []string
		for _, column := range columns[1:] {
			fields = append(fields, column+"=excluded."+column)
		}
		q += " ON CONFLICT(" + columns[0] + ") DO UPDATE SET " + strings.Join(fields, ",")
		if table.where != "" {
			q += " WHERE " + table.where
		}
	}
	result, err := tx.Exec(q, row...)
	if err != nil {
		// SQLite может включать значения в сообщение об ошибке.
		return fmt.Errorf("%w (%s)", ErrFullProfileConflict, table.name)
	}
	if count, err := result.RowsAffected(); err != nil || count != 1 {
		return fmt.Errorf("%w (%s)", ErrFullProfileConflict, table.name)
	}
	return nil
}

type profileSessionKey struct {
	id, agent, started string
}

func profileSessionConsumers(tx *sql.Tx) (map[profileSessionKey]int64, error) {
	out := make(map[profileSessionKey]int64)
	rows, err := tx.Query("SELECT id,agent,started,consumer_id FROM memory_sessions WHERE consumer_id<>0")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var key profileSessionKey
		var consumer int64
		if err := rows.Scan(&key.id, &key.agent, &key.started, &consumer); err != nil {
			return nil, err
		}
		out[key] = consumer
	}
	return out, rows.Err()
}

func applyProfileBatch(tx *sql.Tx, name string, tables []profileTable, raw json.RawMessage) error {
	batch := make(profileBatch, len(tables))
	if !bytes.Equal(raw, fullProfileDeleted) {
		if err := decodeProfileValue(raw, &batch); err != nil {
			return err
		}
		if len(batch) != len(tables) {
			return errors.New("несовместимая версия раздела профиля")
		}
	}
	var consumers map[profileSessionKey]int64
	if name == "memory" {
		var err error
		consumers, err = profileSessionConsumers(tx)
		if err != nil {
			return err
		}
	}
	for i := len(tables) - 1; i >= 0; i-- {
		if _, err := tx.Exec("DELETE FROM " + tables[i].name); err != nil {
			return err
		}
	}
	for i, table := range tables {
		for _, row := range batch[i] {
			if table.name == "memory_sessions" && len(row) == len(fullProfileColumns(table)) {
				id, _ := row[0].(json.Number)
				agent, _ := row[2].(string)
				started, _ := row[4].(string)
				row[1] = json.Number(fmt.Sprint(consumers[profileSessionKey{id.String(), agent, started}]))
			}
			if err := insertProfileRow(tx, table, row, false); err != nil {
				return err
			}
		}
	}
	if name == "memory" {
		if _, err := tx.Exec("DELETE FROM memory_vectors; DELETE FROM memories_fts; INSERT INTO memories_fts(rowid,text) SELECT id,text FROM memories"); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) applyProfileRecord(tx *sql.Tx, kind, key string, table profileTable, raw json.RawMessage) error {
	if key == "" || (kind == "setting" && !fullProfileSetting(key)) || (kind == "secret" && !fullProfileSecretName(key)) ||
		(kind == "private" && strings.HasPrefix(key, projectMemoryVaultPrefix)) {
		return errors.New("запись вне состава профиля")
	}
	if bytes.Equal(raw, fullProfileDeleted) {
		q := "DELETE FROM " + table.name + " WHERE " + table.order + "=?"
		if table.where != "" {
			q += " AND " + table.where
		}
		_, err := tx.Exec(q, key)
		return err
	}
	var row []any
	if err := decodeProfileValue(raw, &row); err != nil {
		return err
	}
	if len(row) != len(fullProfileColumns(table)) || row[0] != key {
		return errors.New("ключ записи профиля не совпадает")
	}
	switch kind {
	case "private":
		var item PersonalItem
		value, ok := row[2].(string)
		if !ok || row[1] != personalKind || row[6] != SecretByCore ||
			json.Unmarshal([]byte(value), &item) != nil || item.ID != key || !strings.HasPrefix(key, "_") {
			return errors.New("запись личного хранилища вне состава профиля")
		}
		return s.applyProfileSealedRow(tx, table, row, 2)
	case "draft":
		if row[5] != MailDraftEditing {
			return errors.New("передача состояния отправки черновика запрещена")
		}
	case "secret":
		if row[6] != SecretByHuman || (row[1] != SecretPassword && row[1] != SecretToken && row[1] != SecretOther) {
			return errors.New("секрет вне состава профиля")
		}
		return s.applyProfileSealedRow(tx, table, row, 2)
	case "setting":
		if fullProfileSecretSetting(key) {
			return s.applyProfileSealedRow(tx, table, row, 1)
		}
		value, ok := row[1].(string)
		if !ok || secret.Encrypted(value) {
			return errors.New("недопустимое значение настройки профиля")
		}
	}
	return insertProfileRow(tx, table, row, true)
}

func (s *Store) applyProfileSealedRow(tx *sql.Tx, table profileTable, row []any, index int) error {
	plain, ok := row[index].(string)
	if !ok {
		return errors.New("недопустимое значение секрета профиля")
	}
	sealed, err := s.profileSeal(plain)
	if err != nil {
		return err
	}
	row[index] = sealed
	return insertProfileRow(tx, table, row, true)
}

func (s *Store) profileGroupsTx(tx *sql.Tx, name, directory string) (FullProfileSnapshot, error) {
	out, err := s.readProfileGroups(tx, name)
	if err == nil && (name == "" || strings.HasPrefix(name, "file/")) {
		err = readProfileFiles(tx, out, name, directory, false)
	}
	return out, err
}

func (s *Store) applyProfileGroupTx(tx *sql.Tx, name string, raw json.RawMessage, directory string) error {
	if tables, ok := fullProfileBatches[name]; ok {
		return applyProfileBatch(tx, name, tables, raw)
	}
	kind, key, _ := strings.Cut(name, "/")
	if kind == "file" {
		return applyProfileFile(tx, key, raw, directory)
	}
	table, ok := fullProfileRecords[kind]
	if !ok {
		return errors.New("неизвестный раздел данных профиля")
	}
	return s.applyProfileRecord(tx, kind, key, table, raw)
}

func (s *Store) notifyProfileGroups(names []string) {
	for _, name := range names {
		if key, ok := strings.CutPrefix(name, "setting/"); ok {
			s.bumpSetting(key)
		}
	}
	if len(names) != 0 {
		s.touch(ScreenChats, ScreenFiles, ScreenInbox, ScreenTasks)
	}
}

// ApplyFullProfileSnapshot принимает частичный снимок и сравнивает базовую
// ревизию каждой изменившейся группы с текущей записью в той же транзакции.
func (s *Store) ApplyFullProfileSnapshot(base map[string]string, incoming FullProfileSnapshot, fileRoot ...string) error {
	return s.applyFullProfileSnapshot(base, incoming, profileFileRoot(fileRoot), nil)
}

func (s *Store) applyFullProfileSnapshot(base map[string]string, incoming FullProfileSnapshot, directory string, owner *profileCopyOwner) error {
	if len(incoming.Groups) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if owner != nil {
		if err := prepareProfileOwnership(tx); err != nil {
			return err
		}
	}
	var names []string
	for name, raw := range incoming.Groups {
		current, err := s.profileGroupsTx(tx, name, directory)
		if err != nil {
			return err
		}
		revision := current.Revisions()[name]
		if len(raw) == 0 || !json.Valid(raw) {
			return errors.New("повреждена запись профиля")
		}
		if revision == profileGroupRevision(name, raw) {
			continue
		}
		if revision != base[name] {
			return ErrFullProfileConflict
		}
		if owner != nil {
			if err := markProfileOwnership(tx, *owner, name, revision != "", directory); err != nil {
				return err
			}
		}
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if err := s.applyProfileGroupTx(tx, name, incoming.Groups[name], directory); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.notifyProfileGroups(names)
	return nil
}
