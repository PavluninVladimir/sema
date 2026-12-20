package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/secret"
	"github.com/PavluninVladimir/sema/server/internal/store"
	"github.com/PavluninVladimir/sema/server/internal/tg"
)

// tgRidMain — что Telegram отвечает на повтор random_id (add-agent-harness,
// задача 2.6): одно сообщение @имя дважды с одним номером, второй раз по
// новому соединению, как повтор после обрыва.
//
//	semacheck tg-rid <копия sema.db> <@имя>
//
// Только с разрешения владельца: сообщение уходит настоящему человеку от его
// имени. База — копия (`sqlite3 /data/sema.db ".backup /tmp/rid.db"`): открытие
// хранилища проходит миграции, живую базу так трогать нельзя. Ключ — SEMA_KEY,
// как у сервера; учётку выбирает SEMA_TG_ACCOUNT, если их больше одной.
func tgRidMain(args []string) {
	if len(args) != 2 {
		log.Fatal("нужно: semacheck tg-rid <копия sema.db> <@имя>")
	}
	if strings.HasSuffix(args[0], "/data/sema.db") || args[0] == "sema.db" {
		log.Fatal("это похоже на живую базу: нужна копия")
	}
	st, err := store.Open(args[0])
	if err != nil {
		log.Fatal(err)
	}
	defer st.Close()
	box, err := secret.New(os.Getenv("SEMA_KEY"))
	if err != nil || box == nil {
		log.Fatal("нет SEMA_KEY")
	}
	st.UseSecretBox(box)

	idRaw, ok1 := st.SecretValue("tg:api_id")
	hash, ok2 := st.SecretValue("tg:api_hash")
	id, err := strconv.Atoi(strings.TrimSpace(idRaw))
	if !ok1 || !ok2 || err != nil {
		log.Fatal("нет ключей приложения Telegram")
	}
	accs, err := st.TGAccounts()
	if err != nil {
		log.Fatal(err)
	}
	var acc *store.TGAccount
	want := os.Getenv("SEMA_TG_ACCOUNT")
	for _, a := range accs {
		tail := a.Phone
		if len(tail) > 4 {
			tail = "…" + tail[len(tail)-4:]
		}
		fmt.Printf("учётка %s «%s»: отправка %v, сессия %v\n", tail, a.Title, a.CanSend, a.Session != "")
		if (want == "" && len(accs) == 1) || a.Phone == want {
			acc = a
		}
	}
	if acc == nil {
		log.Fatal("учётка не выбрана: задайте SEMA_TG_ACCOUNT")
	}
	if !acc.CanSend || acc.Session == "" {
		log.Fatal("у учётки выключена отправка или нет сессии")
	}

	text := "Сёма проверяет повтор отправки (random_id). Если это сообщение пришло дважды — Telegram повтор не узнал. Можно удалить."
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	res, err := tg.New(tg.Creds{AppID: id, AppHash: strings.TrimSpace(hash)}, acc.Session).ProbeRandomID(ctx, args[1], text)
	if err != nil {
		log.Fatalf("первая отправка не прошла: %v", err)
	}
	fmt.Println("первое сообщение:", res.FirstID)
	switch {
	case res.SecondErr != "":
		fmt.Println("повтор с тем же random_id: ошибка", res.SecondErr)
	case res.SecondID == res.FirstID:
		fmt.Println("повтор с тем же random_id: Telegram вернул то же сообщение", res.SecondID)
	default:
		fmt.Println("повтор с тем же random_id: НОВОЕ сообщение", res.SecondID, "— повтор не узнан")
	}
}
