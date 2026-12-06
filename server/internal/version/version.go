// Пакет version — версия сборки Сёмы. Номер «главная.младшая.выпуск»
// считает version.sh и зашивает сборка (`-ldflags -X
// …/internal/version.Version=1.0.3`): «главная.младшая» — файл VERSION
// рядом, номер выпуска растёт с каждым слиянием в main. Сборка без метки
// (go run, тесты, образ без --build-arg) показывает «1.0-dev».
// Версия видна на «Здоровье», в `-doctor` и в ответе /api/health — по ней
// видно, что за сборка стоит у человека, когда он присылает журнал.
//
// Отпечаток коммита сюда не идёт нарочно: «1.0.3» человек читает и
// сравнивает, а сорок шестнадцатеричных знаков — нет. Коммит выпуска
// виден на GitHub у выпуска с тем же номером.
package version

import (
	_ "embed"
	"strings"
)

// Version — задаётся сборкой; пусто — сборка без метки (go run, тесты).
var Version string

//go:embed VERSION
var base string

// Base — «главная.младшая» из файла VERSION.
func Base() string { return strings.TrimSpace(base) }

// String — версия для показа: номер сборки, иначе «<главная.младшая>-dev».
func String() string {
	if v := strings.TrimSpace(Version); v != "" {
		return v
	}
	return Base() + "-dev"
}
