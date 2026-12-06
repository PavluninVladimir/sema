package store

import "testing"

func TestProviderRemovalRollsBackOnChangedSettings(t *testing.T) {
	st := vaultStore(t)
	const key = "model:тест"
	if err := st.SaveSecret(&Secret{Name: key, Kind: SecretToken}, "test-key"); err != nil {
		t.Fatal(err)
	}
	changes := []SettingChange{
		{Key: "models.json", After: "[]"},
		{Key: "models_removed", Before: "устарело", After: "[]"},
	}
	if err := st.ApplyProviderRemoval(changes, "", key); err == nil {
		t.Fatal("удаление прошло с устаревшими настройками")
	}
	if got := st.Setting("models.json", ""); got != "" {
		t.Fatalf("часть удаления сохранилась: %q", got)
	}
	if got, _ := st.SecretValue(key); got != "test-key" {
		t.Fatal("ключ исчез после отклонения удаления")
	}
}
