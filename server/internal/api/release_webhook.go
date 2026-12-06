package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

const (
	releaseWebhookPath  = "/api/webhooks/github-release"
	releaseSignalDir    = ".release-webhook"
	releaseScheduleFile = ".release-schedule-minutes"
)

// releaseVersion — номер выпуска «1.0.3»; прежний вид «build-<коммит>»
// принимается, чтобы выпуск до смены нумерации не считался подделкой
var releaseVersion = regexp.MustCompile(`^(?:[0-9]{1,4}\.[0-9]{1,4}\.[0-9]{1,6}|build-[0-9a-f]{40})$`)
var releaseImmediate = store.Careful(store.DefFlag("release.webhook_immediate", true))
var releaseSchedule = store.Careful(store.DefFlag("release.schedule", true))
var releaseInterval = store.Careful(store.DefPositive("release.schedule_minutes", 15, 1, 1440))

type githubReleaseNotice struct {
	Repository string `json:"repository"`
	Version    string `json:"version"`
	Sent       int64  `json:"sent"`
}

func (s *Server) handleGitHubRelease(w http.ResponseWriter, r *http.Request) {
	key := os.Getenv("SEMA_RELEASE_WEBHOOK_SECRET")
	signature, ok := strings.CutPrefix(r.Header.Get("X-Hub-Signature-256"), "sha256=")
	if len(key) < 32 || !ok || len(signature) != 64 {
		http.NotFound(w, r)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 128<<10))
	if err != nil {
		http.Error(w, "неверное извещение о выпуске", http.StatusBadRequest)
		return
	}
	provided, err := hex.DecodeString(signature)
	mac := hmac.New(sha256.New, []byte(key))
	_, _ = mac.Write(raw)
	if err != nil || !hmac.Equal(provided, mac.Sum(nil)) {
		http.NotFound(w, r)
		return
	}
	notice, err := decodeGitHubRelease(r.Header.Get("X-GitHub-Event"), raw)
	if err != nil {
		http.Error(w, "неверное извещение о выпуске", http.StatusBadRequest)
		return
	}
	if notice.Version == "" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if _, err := s.eng.Store().PutNotification(&store.Notification{
		Key: "github-release:" + notice.Version, Source: "core", Level: "ok",
		Title: "Опубликована версия Сёмы " + notice.Version, Summary: "выпуск на GitHub", State: store.NotifyOpen,
	}); err != nil {
		http.Error(w, "не удалось сохранить извещение", http.StatusServiceUnavailable)
		return
	}
	if s.eng.Store().SettingFlag(releaseImmediate) {
		if err := s.requestReleaseCheck(); err != nil {
			http.Error(w, "не удалось запустить проверку обновления", http.StatusServiceUnavailable)
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func decodeGitHubRelease(event string, raw []byte) (githubReleaseNotice, error) {
	var notice githubReleaseNotice
	if event == "" {
		// Временная совместимость с отправителями из старых выпусков.
		if json.Unmarshal(raw, &notice) != nil || !strings.EqualFold(releaseRepository(), notice.Repository) ||
			!releaseVersion.MatchString(notice.Version) || time.Since(time.Unix(notice.Sent, 0)).Abs() > 10*time.Minute {
			return githubReleaseNotice{}, errors.New("неверный формат предыдущего отправителя")
		}
		return notice, nil
	}
	var payload struct {
		Action     string
		Repository struct {
			FullName string `json:"full_name"`
		}
		Release struct {
			TagName           string    `json:"tag_name"`
			PublishedAt       time.Time `json:"published_at"`
			Draft, Prerelease bool
		}
	}
	if json.Unmarshal(raw, &payload) != nil ||
		!strings.EqualFold(payload.Repository.FullName, releaseRepository()) {
		return notice, errors.New("неверный репозиторий")
	}
	if event == "ping" || event == "release" && payload.Action != "published" {
		return notice, nil
	}
	if event != "release" || payload.Release.Draft || payload.Release.Prerelease ||
		!releaseVersion.MatchString(payload.Release.TagName) ||
		time.Since(payload.Release.PublishedAt).Abs() > 10*time.Minute {
		return notice, errors.New("неподходящий выпуск")
	}
	return githubReleaseNotice{Repository: payload.Repository.FullName, Version: payload.Release.TagName,
		Sent: payload.Release.PublishedAt.Unix()}, nil
}

func (s *Server) writeReleaseSchedule(enabled bool, minutes int) error {
	if !enabled {
		minutes = 0
	}
	dir := s.eng.DataDir()
	file, err := os.CreateTemp(dir, ".release-schedule-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.WriteString(strconv.Itoa(minutes) + "\n")
	if err := errors.Join(err, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), filepath.Join(dir, releaseScheduleFile))
}

func (s *Server) saveReleaseSettings(req actionRequest) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	params := []settingParam{
		{"immediate", releaseImmediate.Key, "немедленная проверка обновления"},
		{"scheduled", releaseSchedule.Key, "проверка обновлений по расписанию"},
		{"interval", releaseInterval.Key, "интервал проверки обновлений"},
	}
	scheduled, hasScheduled := req.Params["scheduled"]
	interval, hasInterval := req.Params["interval"]
	if !hasScheduled && !hasInterval {
		return s.saveSettings(req, params...)
	}
	st := s.eng.Store()
	enabled, minutes := st.SettingFlag(releaseSchedule), st.SettingInt(releaseInterval)
	if hasScheduled {
		value, err := releaseSchedule.Check(scheduled)
		if err != nil {
			return err
		}
		enabled = value == "1"
	}
	if hasInterval {
		value, err := releaseInterval.Check(interval)
		if err != nil {
			return err
		}
		minutes, _ = strconv.Atoi(value)
	}
	if immediate, ok := req.Params["immediate"]; ok {
		if _, err := releaseImmediate.Check(immediate); err != nil {
			return err
		}
	}
	if err := s.writeReleaseSchedule(enabled, minutes); err != nil {
		return err
	}
	if err := s.saveSettings(req, params...); err != nil {
		return errors.Join(err, s.writeReleaseSchedule(st.SettingFlag(releaseSchedule), st.SettingInt(releaseInterval)))
	}
	return nil
}

func releaseRepository() string {
	if repository := os.Getenv("SEMA_RELEASE_REPOSITORY"); repository != "" {
		return repository
	}
	return "PavluninVladimir/sema"
}

func (s *Server) requestReleaseCheck() error {
	// Пустой файл — только сигнал. Хост находит выпуск самостоятельно.
	path := filepath.Join(s.eng.DataDir(), releaseSignalDir, "request")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrExist) {
		return nil // Служба на хосте ещё не настроена или сигнал уже ожидает её.
	}
	if err != nil {
		return err
	}
	return file.Close()
}
