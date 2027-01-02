package api

import (
	"encoding/json"
	"fmt"
	"github.com/PavluninVladimir/sema/server/internal/auth"
	"github.com/PavluninVladimir/sema/server/internal/store"
	"io"
	"net/http"
	"strings"
)

type vaultField struct{ key, label string }
type vaultType struct {
	key, title string
	fields     []vaultField
}

var vaultTypes = []vaultType{
	{"login", "Логин", []vaultField{{"login", "Логин"}, {"password", "Пароль"}, {"url", "Сайт"}}},
	{"card", "Карта", []vaultField{{"number", "Номер карты"}, {"holder", "Имя на карте"}, {"expiry", "Срок действия"}}},
	{"identity", "Личная информация", []vaultField{{"name", "Имя и фамилия"}, {"phone", "Телефон"}, {"email", "Почта"}, {"address", "Адрес"}}},
	{"note", "Заметка", []vaultField{{"body", "Текст заметки"}}},
	{"ssh", "Ключ SSH", nil},
	{"folder", "Папка", nil},
}

func vaultKind(key string) *vaultType {
	for i := range vaultTypes {
		if vaultTypes[i].key == key {
			return &vaultTypes[i]
		}
	}
	return nil
}
func vaultFind(items []store.PersonalItem, id string) *store.PersonalItem {
	for i := range items {
		if items[i].ID == id {
			return &items[i]
		}
	}
	return nil
}
func (s *Server) buildVault(doc *Document, screen string) error {
	items, err := s.eng.Store().PersonalItems()
	if err != nil {
		return err
	}
	_, id, tab := splitEntity(screen)
	doc.Layout = "wide"
	doc.Heading = "Хранилище"
	add := func(c Component) { doc.Components = append(doc.Components, c) }
	back := func() {
		add(Component{Type: "crumb", Actions: []Action{calendarLink("vault", "‹ Хранилище")}})
	}
	row := func(label, caption, target string) {
		add(Component{Type: "row", Title: label, Caption: caption, Actions: []Action{calendarLink(target, "Открыть")}})
	}
	if id == "new" {
		back()
		doc.Heading = "Создать"
		if tab == "" {
			for _, k := range vaultTypes {
				target := "vault@new~" + k.key
				if k.key == "ssh" {
					target = entityAddr(secretsScreen, secretsNew, "")
				}
				add(Component{Type: "row", Title: k.title, Actions: []Action{calendarLink(target, k.title)}})
			}
			return nil
		}
		k := vaultKind(tab)
		if k == nil || tab == "ssh" {
			return fmt.Errorf("неизвестный вид записи")
		}
		doc.Heading = k.title
		fields := []Field{{Type: "text", Name: "title", Label: "Название"}}
		for _, f := range k.fields {
			fields = append(fields, Field{Type: "secure", Name: f.key, Label: f.label})
		}
		if tab != "folder" {
			options := []string{"Без папки"}
			for _, v := range items {
				if v.Kind == "folder" {
					options = append(options, v.Title)
				}
			}
			if len(options) > 1 {
				fields = append(fields, Field{Type: "picker", Name: "folder", Label: "Папка", Options: options, Value: options[0]})
			}
		}
		add(Component{Type: "form", ID: "vault-" + tab, Style: formRows, Fields: fields, Submit: &Action{Action: "vault_add", Target: tab, Label: "Сохранить", Style: "primary"}})
		return nil
	}
	if id != "" {
		v := vaultFind(items, id)
		if v == nil {
			return fmt.Errorf("запись не найдена")
		}
		back()
		doc.Heading = v.Title
		k := vaultKind(v.Kind)
		if k == nil {
			return fmt.Errorf("неизвестный вид записи")
		}
		doc.Subheading = k.title
		for _, f := range k.fields {
			if v.Fields[f.key] != "" {
				add(Component{Type: "row", Title: f.label, Actions: []Action{{Action: "$vault_copy", Target: id + ":" + f.key, Label: "Скопировать", Confirm: "Скопировать поле «" + f.label + "» в системный буфер обмена? Его смогут прочитать другие приложения."}}})
			}
		}
		for _, child := range items {
			if child.Folder == id {
				row(child.Title, "", "vault@"+child.ID)
			}
		}
		add(Component{Type: "row", Actions: []Action{{Action: "vault_delete", Target: id, Label: "Удалить", Confirm: "Удалить «" + v.Title + "» из хранилища?"}}})
		return nil
	}
	doc.ToolbarActions = []Action{{Action: "$goto", Target: "vault@new", Label: "Создать", Style: "primary"}}
	keys, err := s.eng.Store().VaultSecrets()
	if err != nil {
		return err
	}
	caption := plural(len(keys), "секрет", "секрета", "секретов")
	if len(keys) == 0 {
		caption = "Ключи SSH, токены и пароли интеграций"
	}
	add(Component{Type: "row", Style: "catalog-link", Layout: "wide", ID: "vault-secrets",
		Subtitle: sectionTitle[secretsScreen], Caption: caption, Actions: []Action{calendarLink(secretsScreen, sectionTitle[secretsScreen])}})
	for _, v := range items {
		if v.Folder == "" {
			if k := vaultKind(v.Kind); k != nil {
				row(v.Title, k.title, "vault@"+v.ID)
			}
		}
	}
	if len(items) == 0 {
		add(Component{Type: "row", Title: "Личные записи", Caption: "Нажмите «Создать», чтобы добавить логин, карту, личную информацию, заметку, ключ SSH или папку."})
	}
	return nil
}

func (s *Server) vaultAction(req actionRequest) (string, error) {
	if req.Action != "vault_add" && req.Action != "vault_delete" {
		return "", errUnhandled
	}
	if !req.desk {
		return "", fmt.Errorf("только в приложении Сёма")
	}
	st := s.eng.Store()
	items, err := st.PersonalItems()
	if err != nil {
		return "", err
	}
	if req.Action == "vault_delete" {
		if vaultFind(items, req.Target) == nil {
			return "", fmt.Errorf("запись не найдена")
		}
		for _, v := range items {
			if v.Folder == req.Target {
				return "", fmt.Errorf("сначала удалите записи из папки")
			}
		}
		return "vault", st.DeletePersonalItem(req.Target)
	}
	k := vaultKind(req.Target)
	if k == nil || k.key == "ssh" {
		return "", fmt.Errorf("неизвестный вид записи")
	}
	v := store.PersonalItem{Kind: k.key, Title: strings.TrimSpace(req.Params["title"]), Fields: map[string]string{}}
	if v.Title == "" || len([]rune(v.Title)) > 120 {
		return "", fmt.Errorf("укажите название до 120 символов")
	}
	folder := req.Params["folder"]
	for _, old := range items {
		if old.Kind != "folder" {
			continue
		}
		if k.key == "folder" && old.Title == v.Title {
			return "", fmt.Errorf("такая папка уже есть")
		}
		if old.Title == folder {
			v.Folder = old.ID
		}
	}
	if k.key == "folder" && (v.Title == "Без папки" || folder != "") {
		return "", fmt.Errorf("выберите другое название папки")
	}
	if folder != "" && folder != "Без папки" && v.Folder == "" {
		return "", fmt.Errorf("папка не найдена")
	}
	for _, f := range k.fields {
		value := req.Params[f.key]
		if len(value) > 65536 {
			return "", fmt.Errorf("слишком длинное поле")
		}
		if strings.TrimSpace(value) != "" {
			v.Fields[f.key] = value
		}
	}
	if k.key != "folder" && len(v.Fields) == 0 {
		return "", fmt.Errorf("заполните хотя бы одно поле")
	}
	id, err := st.AddPersonalItem(v)
	if err != nil {
		return "", err
	}
	return "vault@" + id, nil
}

func (s *Server) handleVaultField(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	if s.auth.Identify(r).Kind != "desk" || auth.ProfilePeer(r) != "" {
		w.WriteHeader(403)
		return
	}
	var input struct{ Target, Project string }
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512))
	if decoder.Decode(&input) != nil || decoder.Decode(new(any)) != io.EOF {
		w.WriteHeader(400)
		return
	}
	id, key, _ := strings.Cut(input.Target, ":")
	st := s.eng.Store()
	var v *store.PersonalItem
	note := "Копирование поля"
	if input.Project != "" {
		if !exactHeader(r, localSecretsHeader, "1") || !exactHeader(r, profilePeerHeader, "local") ||
			!st.IsSourceDesk() || !projectVaultRecordID.MatchString(id) {
			w.WriteHeader(403)
			return
		}
		if item, err := st.PersonalProjectItem(input.Project, id); err == nil {
			if typ := vaultKind(item.Kind); typ != nil {
				for _, field := range typ.fields {
					if field.key == key {
						v = &item
						break
					}
				}
			}
		}
		note = "Открытие поля"
	} else if items, err := st.PersonalItems(); err == nil {
		v = vaultFind(items, id)
	}
	if v == nil || v.Fields[key] == "" {
		w.WriteHeader(404)
		return
	}
	st.LogSecret(store.SecretUse{Name: id, Who: "Сёма на Mac", Granted: true, Note: note})
	_, _ = w.Write([]byte(v.Fields[key]))
}
