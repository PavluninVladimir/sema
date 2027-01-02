package auth

import (
	"context"
	"net/http"
)

// Запрос через файл-сокет. Сёма на Mac может говорить со своим Сёмой не по
// порту, а через сокет в каталоге данных (`SEMA_LISTEN=unix:<путь>`): порта
// тогда нет совсем, а открыть сокет может только владелец файла — права
// 0600. Значит, такой запрос пришёл с этой машины от того же пользователя,
// и для пропуска приложения и для «этой машины» он равен петле.
//
// Отметку ставит сервер, принявший соединение (`api.connContext`), — из
// запроса её не подделать: заголовков и адресов она не читает.

type socketKey struct{}

// MarkSocket — соединение принято на файл-сокете.
func MarkSocket(ctx context.Context) context.Context {
	return context.WithValue(ctx, socketKey{}, true)
}

// ViaSocket — запрос пришёл через файл-сокет.
func ViaSocket(r *http.Request) bool {
	v, _ := r.Context().Value(socketKey{}).(bool)
	return v
}
