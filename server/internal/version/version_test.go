package version

import (
	"regexp"
	"testing"
)

// Файл VERSION читают version.sh и CI: «главная.младшая» без хвостов, иначе
// номер выпуска не сложится и выпуск не опубликуется.
func TestBaseIsMajorMinor(t *testing.T) {
	if !regexp.MustCompile(`^[0-9]{1,4}\.[0-9]{1,4}$`).MatchString(Base()) {
		t.Fatalf("VERSION = %q, ждали «главная.младшая», например 1.0", Base())
	}
}

// Сборка без метки — номер с «-dev», а не отпечаток коммита: человек
// читает и сравнивает номер, сорок шестнадцатеричных знаков — нет.
func TestStringWithoutLabelIsDev(t *testing.T) {
	old := Version
	defer func() { Version = old }()
	Version = ""
	if got, want := String(), Base()+"-dev"; got != want {
		t.Fatalf("String() = %q, ждали %q", got, want)
	}
	Version = " 1.0.7 "
	if got := String(); got != "1.0.7" {
		t.Fatalf("String() = %q, ждали 1.0.7", got)
	}
}
