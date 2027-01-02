package auth

import (
	"crypto/subtle"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
)

// Пропуск приложения на Mac. Настольное приложение запускает Сёму у себя внутри и
// говорит с ним по петле или через файл-сокет. Браузера там нет, первый ключ
// входа завести негде, а открыть петлю всем (auth.local_open) значит пустить
// к Сёме любую программу этой машины. Поэтому приложение при каждом запуске
// придумывает случайный пропуск и передаёт его переменной окружения
// SEMA_DESK_TOKEN. Сёма читает её один раз при старте и сразу убирает из
// окружения: команды, модули и инструменты, которые он запускает, пропуска
// не наследуют. Пропуск действует только по петле или через сокет и только
// пока жив процесс: в базу он не пишется, и после перезапуска приложение
// придумывает новый.

// DeskTokenEnv — переменная, в которой Сёма на Mac передаёт пропуск.
const DeskTokenEnv = "SEMA_DESK_TOKEN"

// deskTokenMin — короче пропуск не принимается: его не придумывают руками,
// а короткий подбирается перебором.
const deskTokenMin = 32

var deskToken atomic.Pointer[string]

// TakeDeskToken забирает пропуск из окружения и убирает переменную.
// Пусто — Сёма запущен не приложением, и пропуска нет вовсе.
func TakeDeskToken() (string, error) {
	v := strings.TrimSpace(os.Getenv(DeskTokenEnv))
	_ = os.Unsetenv(DeskTokenEnv)
	if v == "" {
		deskToken.Store(nil)
		return "", nil
	}
	if len(v) < deskTokenMin {
		deskToken.Store(nil)
		return "", fmt.Errorf("пропуск приложения на Mac короче %d знаков — не принят", deskTokenMin)
	}
	deskToken.Store(&v)
	return v, nil
}

// DeskOn — Сёму запустило приложение, и пропуск действует.
func DeskOn() bool { return deskToken.Load() != nil }

func deskMatch(v string) bool {
	p := deskToken.Load()
	if p == nil || v == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(*p), []byte(v)) == 1
}

// IsLoopback — запрос пришёл по петле этой машины (или через файл-сокет) и
// не через прокси. Строже IsLocal: частная сеть сюда не входит, какой бы ни
// была настройка auth.local_scope, — пропуск приложения не для соседних машин.
func IsLoopback(r *http.Request) bool {
	if r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("X-Real-IP") != "" {
		return false
	}
	if ViaSocket(r) {
		return true
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// AsDesk — запрос от имени приложения: так временная дверь для браузера
// (api/door.go) пропускает того, кто предъявил её билет. Пропуска нет —
// false, и запрос не меняется.
func AsDesk(r *http.Request) bool {
	p := deskToken.Load()
	if p == nil {
		return false
	}
	r.Header.Set("Authorization", "Bearer "+*p)
	return true
}

// deskIdentity — запрос пришёл от Сёма на Mac: верный пропуск и петля.
func deskIdentity(r *http.Request, bearer string) bool {
	return deskMatch(bearer) && IsLoopback(r)
}
