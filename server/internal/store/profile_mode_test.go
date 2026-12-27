package store

import "testing"

func TestProfileMode(t *testing.T) {
	st := testStore(t)
	if mode := st.ProfileMode(); mode != ProfileNormal {
		t.Fatalf("режим существующего профиля: %s", mode)
	}
	for _, mode := range []string{ProfileLocal, ProfileHybrid, ProfileNormal} {
		if err := st.SetProfileMode(mode); err != nil {
			t.Fatal(err)
		}
		if got := st.ProfileMode(); got != mode {
			t.Errorf("сохранён %s, прочитан %s", mode, got)
		}
	}
	if err := st.SetProfileMode("другое"); err == nil || st.ProfileMode() != ProfileNormal {
		t.Fatalf("неизвестный режим изменил настройки: %v", err)
	}
	if err := st.SetSetting(ProfileMode.Key, "другое"); err != nil {
		t.Fatal(err)
	}
	if mode := st.ProfileMode(); mode != ProfileLocal {
		t.Errorf("неизвестное значение в базе открыло передачу: %s", mode)
	}
}
