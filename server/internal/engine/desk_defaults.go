package engine

import "github.com/PavluninVladimir/sema/server/internal/store"

// Удаляем только нетронутые инструкции из прежней поставки. Скилл,
// изменённый вручную или нужный модулю/открытой правке, остаётся в базе.
func (e *Engine) removeDeskDefaults() error {
	list, err := e.store.Skills()
	if err != nil || len(list) == 0 {
		return err
	}
	needed := map[string]bool{}
	for _, m := range e.Modules() {
		for _, name := range m.Skills {
			needed[name] = true
		}
	}
	drafts, err := e.store.SkillDrafts(store.DraftOpen, 1000)
	if err != nil {
		return err
	}
	for _, d := range drafts {
		needed[d.Name] = true
	}
	for _, k := range list {
		if k.Source != store.SkillBuiltin || k.EditedBy != "" || needed[k.Name] || skillHash(k) != k.Hash {
			continue
		}
		if _, ok := BuiltinSkillText(k.Name); !ok {
			continue
		}
		if err := e.store.DeleteSkill(k.Name); err != nil {
			return err
		}
	}
	return nil
}
