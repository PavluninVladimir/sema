package engine

import (
	"context"
	"log"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

// Таймер работает независимо от длительности проходов фоновых задач.
// Сверка настенных часов нужна после сна и ручного перевода времени.
func (e *Engine) runSignals(ctx context.Context) {
	for ctx.Err() == nil {
		at, err := e.store.NextSignal(ctx)
		wait := time.Minute
		var deadline time.Time
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			log.Printf("планировщик напоминаний: %v", err)
			wait = time.Second
		} else if at != 0 {
			due := time.Unix(at, 0)
			if time.Until(due) <= 0 {
				a, n, err := e.store.FireSignal(time.Now())
				if err != nil {
					log.Printf("сигнал задачи: %v", err)
					wait = time.Second
				} else {
					if n != nil {
						if e.signalDesktop && a.Mode != "push" {
							go e.desktopSignal(ctx, n, a.Mode == "alarm")
						} else {
							e.deliver(n)
						}
					}
					continue
				}
			} else {
				deadline = due
			}
		}
		waitForSignal(ctx, e.store.SignalChanges(), wait, deadline, time.Now)
	}
}

// Монотонные часы могут останавливаться во сне. Пока есть сигнал,
// сверяем абсолютный срок раз в секунду без чтения БД и сохраняем точное
// время последнего интервала. Без сигналов остаётся редкая фоновая сверка.
func waitForSignal(ctx context.Context, changes <-chan struct{}, wait time.Duration, deadline time.Time, now func() time.Time) {
	recheck := now().Add(wait)
	remaining := func() time.Duration {
		t := now()
		if deadline.IsZero() {
			return recheck.Sub(t)
		}
		return min(recheck.Sub(t), deadline.Sub(t.UTC()))
	}
	delay := remaining()
	if delay <= 0 {
		return
	}
	if !deadline.IsZero() {
		delay = min(delay, time.Second)
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-changes:
			return
		case <-timer.C:
			if left := remaining(); left > 0 {
				timer.Reset(min(left, time.Second))
			} else {
				return
			}
		}
	}
}

// Фильтр действует и при повторной доставке после тихих часов.
func signalChannel(n *store.Notification, kind string) bool {
	if !strings.HasPrefix(n.Key, "task-signal:") {
		return true
	}
	if strings.HasPrefix(n.Ref, "task-signal:push:") {
		return kind == "web"
	}
	return kind == "mac"
}
func signalDevice(n *store.Notification, id int64) bool {
	if !strings.HasPrefix(n.Key, "task-signal:") {
		return true
	}
	raw, ok := strings.CutPrefix(n.Ref, "task-signal:push:")
	return ok && (raw == "0" || raw == strconv.FormatInt(id, 10))
}

// Встроенный сервер уже работает на машине владельца. Текст личной задачи
// не передаётся ни дочернему процессу, ни в уведомление на экране блокировки.
func (e *Engine) desktopSignal(parent context.Context, n *store.Notification, alarm bool) {
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()
	var post, sound *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		sound = exec.CommandContext(ctx, "/usr/bin/afplay", "/System/Library/Sounds/Glass.aiff")
	case "linux":
		post = exec.CommandContext(ctx, "notify-send", "--app-name=Сёма", "Сёма · Напоминание", "Откройте список задач Сёмы.")
		sound = exec.CommandContext(ctx, "paplay", "/usr/share/sounds/freedesktop/stereo/alarm-clock-elapsed.oga")
	default:
		return
	}
	if alarm {
		if err := sound.Start(); err != nil {
			log.Printf("звук будильника: %v", err)
		} else {
			defer sound.Wait()
		}
	}
	if post == nil {
		return
	} // На Mac запрос заранее поставлен самим Desk.
	if err := post.Run(); err != nil {
		log.Printf("системное уведомление: %v", err)
		return
	}
	e.store.MarkDelivered(n.ID, "desk", "")
}
