package managedcode

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"
)

// SEMA_MANAGED_CODE_DRY_DESK — каталог профиля Desk.
// SEMA_MANAGED_CODE_DRY_ROOTS — JSON-массив явно разрешённых абсолютных путей.
func TestDryRunSelectedProfile(t *testing.T) {
	desk := os.Getenv("SEMA_MANAGED_CODE_DRY_DESK")
	if desk == "" {
		t.Skip("задайте SEMA_MANAGED_CODE_DRY_DESK для локальной проверки")
	}
	var roots []string
	if err := json.Unmarshal([]byte(os.Getenv("SEMA_MANAGED_CODE_DRY_ROOTS")), &roots); err != nil || len(roots) == 0 {
		t.Fatal("укажите явно разрешённые корни в SEMA_MANAGED_CODE_DRY_ROOTS")
	}
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal("не удалось открыть временное хранилище")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	stats := new(scanStats)
	started := time.Now()
	m, err := s.scan(ctx, desk, roots, stats)
	if err != nil {
		t.Fatal("проверка снимка прервана: проверьте привязки, доступ к выбранным деревьям и предел размера файла")
	}
	elapsed := time.Since(started)
	started = time.Now()
	repeat, err := s.Scan(ctx, desk, roots)
	if err != nil || repeat.Revision != m.Revision {
		t.Fatal("деревья изменились между проверками или повторная проверка не удалась")
	}
	t.Logf("корней=%d файлов=%d байт=%d пропущено_по_пути=%d пропущено_по_типу=%d пропущено_по_содержимому=%d узлов=%d рёбер=%d первый_снимок=%s повтор=%s",
		len(m.Repositories), stats.files, stats.bytes, stats.excludedPaths, stats.excludedTypes, stats.excludedContent,
		stats.graphNodes, stats.graphEdges, elapsed.Round(time.Millisecond), time.Since(started).Round(time.Millisecond))
}
