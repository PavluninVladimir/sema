package engine

import (
	"encoding/json"
	"strconv"
)

// RememberModelSettingsBaseline records only values that still match an
// acknowledged outgoing snapshot. Subsequent imports can replace those values
// as long as no local edit has changed them in the meantime.
func (e *Engine) RememberModelSettingsBaseline(data []byte) error {
	input, err := decodeModelSettings(data)
	if err != nil {
		return err
	}
	baseRaw := e.store.Setting(modelSettingsBaseKey, "")
	baseline := make(map[string]string)

	roleRaw := e.store.Setting(rolesKey, "")
	var roles []Role
	if err := modelTransferRead(roleRaw, &roles); err != nil {
		return err
	}
	roleSnapshots := make(map[string]modelTransferRole, len(input.Roles))
	for _, r := range input.Roles {
		roleSnapshots[r.Name] = r
	}
	for _, r := range roles {
		snapshot := modelTransferRole{r.Name, r.Model, r.Spare, r.Timeout}
		if snapshot == roleSnapshots[r.Name] {
			raw, _ := json.Marshal(snapshot)
			baseline["role:"+r.Name] = string(raw)
		}
	}
	p := modelSettingsPlan{}
	p.setting(rolesKey, roleRaw, roleRaw)
	for _, opt := range []struct{ key, incoming string }{
		{modelActiveKey, input.Options.Active},
		{defaultSpareKey, input.Options.Spare},
		{modelsMaxOutputKey, modelTransferIntText(input.Options.MaxOut)},
		{modelRoleRestKey, modelTransferIntText(input.Options.RestMins)},
	} {
		local := e.store.Setting(opt.key, "")
		p.setting(opt.key, local, local)
		if local != "" && local == opt.incoming {
			baseline[opt.key] = local
		}
	}
	if err := p.collection(modelSettingsBaseKey, baseRaw, baseline, baseRaw != "" || len(baseline) != 0); err != nil {
		return err
	}
	return e.store.CommitModelSettings(p.changes, nil, nil)
}

func modelTransferIntText(value *int) string {
	if value == nil {
		return ""
	}
	return strconv.Itoa(*value)
}

// ResetModelSettingsBaseline forgets the baseline of a previous pairing.
func (e *Engine) ResetModelSettingsBaseline() error {
	return e.store.SetSetting(modelSettingsBaseKey, "")
}
