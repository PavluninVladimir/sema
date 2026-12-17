package api

import (
	"time"

	"github.com/chromedp/chromedp"
)

// chromeStartTimeout — сколько ждать, пока Chrome назовёт адрес DevTools.
// У chromedp по умолчанию 20 секунд, а занятый раннер CI поднимает Chrome
// дольше: 9 декабря 2026 TestBrowserCalendarLocalEvent упал «websocket url
// timeout reached» на 20,4 с, и так же — четыре прогона до него. Падал не
// календарь, а старт браузера, и выпуск не выходил.
const chromeStartTimeout = 90 * time.Second

// chromeOptions — параметры запуска Chrome для браузерных тестов: умолчания
// chromedp, срок старта и свои флаги теста.
func chromeOptions() []chromedp.ExecAllocatorOption {
	return append(chromedp.DefaultExecAllocatorOptions[:], chromedp.WSURLReadTimeout(chromeStartTimeout))
}
