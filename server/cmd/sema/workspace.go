package main

import (
	"os"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

// Файл создаётся исключительно для нового пропуска, без вывода в журнал.
func initWorkspaceOwner(st *store.Store, path string) error {
	created := false
	err := st.InitWorkspaceOwner(func(value string) error {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		created = true
		if _, err = f.WriteString(value + "\n"); err == nil {
			err = f.Sync()
		}
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		return err
	})
	if err != nil && created {
		_ = os.Remove(path)
	}
	return err
}
