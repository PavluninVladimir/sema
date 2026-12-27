package store

import (
	"database/sql"
	"errors"
)

const (
	ProfileNormal = "normal"
	ProfileLocal  = "local"
	ProfileHybrid = "hybrid"
)

var ProfileMode = Careful(DefText("profile.mode", ProfileNormal))

// ProfileMode возвращает политику обработки. Только отсутствие настройки
// означает обычный режим. При ошибке чтения передача остаётся закрытой.
func (s *Store) ProfileMode() string {
	var mode string
	err := s.db.QueryRow("SELECT value FROM settings WHERE key = ?", ProfileMode.Key).Scan(&mode)
	if errors.Is(err, sql.ErrNoRows) {
		return ProfileMode.Default
	}
	switch mode {
	case ProfileNormal, ProfileLocal, ProfileHybrid:
		if err == nil {
			return mode
		}
	}
	return ProfileLocal
}

func (s *Store) SetProfileMode(mode string) error {
	switch mode {
	case ProfileNormal, ProfileLocal, ProfileHybrid:
		return s.SaveSetting(ProfileMode, mode)
	default:
		return errors.New("неизвестный режим обработки профиля")
	}
}
