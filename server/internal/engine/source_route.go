package engine

import (
	"errors"
	"fmt"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

var ErrSourceAssignedElsewhere = errors.New("источник назначен другому устройству")

// RequireSource проверяет назначение перед обращением к внешнему источнику.
func RequireSource(st *store.Store, kind, id string) error {
	allowed, err := st.CanRunSource(kind, id)
	if err != nil {
		return fmt.Errorf("не удалось проверить назначение источника: %w", err)
	}
	if !allowed {
		return ErrSourceAssignedElsewhere
	}
	return nil
}
