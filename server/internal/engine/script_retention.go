package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"path/filepath"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
	"github.com/PavluninVladimir/sema/server/internal/yadisk"
)

const ScriptRetentionKey = "scripts.retention_days"

var scriptRetentionDef = store.DefCount(ScriptRetentionKey, 30, 0, 3650)

func (e *Engine) ScriptRetentionDays() int { return e.store.SettingInt(scriptRetentionDef) }

func (e *Engine) LastScriptCleanup() store.ScriptCleanupReport {
	var report store.ScriptCleanupReport
	_ = json.Unmarshal([]byte(e.store.Setting(store.ScriptCleanupLastKey, "")), &report)
	return report
}

// cleanupBackedUpScripts вызывается после осмотра и подтверждения выгрузки.
func (e *Engine) cleanupBackedUpScripts(ctx context.Context, disk *yadisk.Client, verifiedDir, archive, hash string) string {
	days := e.ScriptRetentionDays()
	if days == 0 {
		return ""
	}
	verify, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	entry, err := disk.Stat(verify, archive)
	if err != nil || hash == "" || !strings.EqualFold(entry.Hash, hash) {
		return " · очистка скриптов пропущена: не подтверждён SHA-256 копии на Яндекс.Диске"
	}
	snapshot, err := store.OpenReadOnly(filepath.Join(verifiedDir, "sema.db"))
	if err != nil {
		return " · очистка скриптов пропущена: " + err.Error()
	}
	defer snapshot.Close()

	report, err := e.store.DeleteBackedUpScripts(snapshot, archive, time.Now().AddDate(0, 0, -days))
	if err != nil {
		return " · очистка скриптов пропущена: " + err.Error()
	}
	if len(report.IDs) == 0 {
		return ""
	}
	log.Printf("очистка скриптов: удалены ID %v · копия %s", report.IDs, report.Archive)
	return fmt.Sprintf(" · удалено скриптов %d · восстановление из %s", len(report.IDs), report.Archive)
}
