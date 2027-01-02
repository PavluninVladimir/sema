package store

import "database/sql"

// ResetSpacePermissions отзывает локальные разрешения в одной транзакции.
// Отзыв не удаляет объекты, уже принятые версии, учётные записи и сертификаты.
// Шлюз и пользователи рабочего пространства не являются агентами компьютеров.
func (f *Federation) ResetSpacePermissions() error {
	f.personal.mu.Lock()
	defer f.personal.mu.Unlock()
	s := f.s
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{
		"UPDATE agents SET allowed='[]' WHERE role<>'шлюз'",
		"DELETE FROM agent_invites WHERE used='' AND role<>'шлюз'",
		"UPDATE memory_consumers SET areas='[]' WHERE kind='mcp'",
		"DELETE FROM development_rules",
		"UPDATE federation_invitations SET revoked=1 WHERE revoked=0",
		"DELETE FROM personal_channels",
		"DELETE FROM federation_grants",
		"DELETE FROM federation_subscriptions",
		"UPDATE federation_requests SET status=CASE WHEN status='running' THEN 'reconciliation_required' ELSE 'revoked' END WHERE status IN ('queued','running','awaiting_confirmation','waiting')",
		"UPDATE work_grants SET revoked=1 WHERE revoked=0 AND peer IN (SELECT id FROM federation_nodes)",
		"UPDATE federation_memberships SET role='paused' WHERE role<>'paused'",
		"UPDATE federation_groups SET leader='' WHERE leader<>''",
		// Без повторного подтверждения обмен не возобновится даже после
		// возвращения права «Обмен». Адрес и ключ остаются для сверки.
		"UPDATE federation_nodes SET local_ok=0 WHERE local_ok<>0",
		"DELETE FROM mail_control WHERE grant_side=1",
		// Не запускаем автоматически загрузку защищённой почты на этом устройстве.
		// Сохраняем прежний маршрут, чтобы его можно было вернуть вручную.
		"UPDATE mail_control SET binding='' WHERE grant_side=0",
		"DELETE FROM model_control",
		"DELETE FROM federation_profile_access",
		"DELETE FROM federation_profile_memory_receive WHERE area LIKE 'folder:%'",
		"UPDATE federation_profile_memory_send SET enabled=0,pending=1 WHERE enabled=1",
		"UPDATE federation_full_profile SET grant_token=''",
	} {
		if _, err = tx.Exec(q); err != nil {
			return err
		}
	}
	changes := make([]SettingChange, 0, 4)
	for _, key := range []string{"agents.federation", "agents.development_enabled", "profile.backend_peer", "profile.full_state"} {
		var before sql.NullString
		if err = tx.QueryRow("SELECT (SELECT value FROM settings WHERE key=?)", key).Scan(&before); err != nil {
			return err
		}
		if key == "profile.full_state" {
			if before.Valid {
				var after string
				if err = tx.QueryRow("SELECT json_remove(?, '$.Grant', '$.GrantCipher', '$.Session', '$.ReturnDigest', '$.ReturnProofCipher', '$.ReturnPrepared')", before.String).Scan(&after); err != nil {
					return err
				}
				changes = append(changes, SettingChange{Key: key, Before: before.String, After: after})
			}
			continue
		}
		if key == "profile.backend_peer" {
			if before.Valid {
				changes = append(changes, SettingChange{Key: key, Before: before.String, Removed: true})
			}
		} else if !before.Valid || before.String != "false" {
			changes = append(changes, SettingChange{Key: key, Before: before.String, After: "false"})
		}
	}
	if err = s.commitSettingChanges(tx, changes, nil); err != nil {
		return err
	}
	clear(f.personal.incoming)
	f.Stop()
	s.touch(ScreenIntegrations, "settings:agents", "settings:devices", "settings:models", "memory")
	return nil
}
