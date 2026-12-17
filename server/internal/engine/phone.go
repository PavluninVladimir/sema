package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/PavluninVladimir/sema/server/internal/phone"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

const PhoneScreen = "settings:phone"

var (
	PhoneAuto  = store.Careful(store.DefFlag("phone.auto", false))
	PhoneCloud = store.Careful(store.DefFlag("phone.cloud", false))
	PhoneFacts = store.Careful(store.DefText("phone.facts", ""))
)

func (e *Engine) newPhone() *phone.Service {
	return &phone.Service{
		Client:  phone.Client{Socket: strings.TrimSpace(os.Getenv("SEMA_PHONE_SOCKET"))},
		Journal: phone.Journal{Dir: filepath.Join(e.conf.Data, "phone-calls")},
		Changed: func() { e.Changed(PhoneScreen) },
		Options: func() phone.Options {
			return phone.Options{
				Auto: e.store.SettingFlag(PhoneAuto), Cloud: e.store.SettingFlag(PhoneCloud) && e.SpeechOutside() == speechAll && !e.NeedsBinding(),
				Voice: phone.VoiceConfig{Key: strings.TrimSpace(os.Getenv("SEMA_PHONE_OPENAI_KEY")), Facts: e.store.SettingText(PhoneFacts)},
			}
		},
	}
}

func (e *Engine) Phone() *phone.Service { return e.phone }

func (e *Engine) runAssignmentCall(ctx context.Context, id int64) (string, bool, error) {
	a, ok := e.store.Assignment(id)
	if !ok || a.State != store.AssignActive || a.Current() == nil {
		return "", true, nil
	}
	step := *a.Current()
	call, claimed, err := e.store.ClaimAssignmentCall(id, step)
	if call == nil && !claimed && err == nil {
		return "", false, nil
	}
	if err == nil {
		if claimed {
			err = errors.New("попытка звонка уже была. Проверьте журнал звонков")
		} else {
			e.Changed(PhoneScreen)
			err = e.phone.Outgoing(call.Number, call.Purpose, func() bool {
				current, ok := e.store.Assignment(id)
				return ok && current.State == store.AssignActive && current.Current() != nil && *current.Current() == step
			})
		}
	}
	a, ok = e.store.Assignment(id)
	if !ok || a.State != store.AssignActive || a.Current() == nil || *a.Current() != step {
		return "", true, nil
	}
	if err != nil {
		message := fmt.Sprintf("Шаг %d · звонок: %s", step.N, err)
		assignTurnOf(ctx).stepped = true
		e.assignWait(ctx, a, message, "")
		return message, true, nil
	}
	e.takeStep(ctx, a.Chat, "done", "Звонок завершён. Аудио и расшифровка в журнале звонков.")
	return "Звонок завершён. Аудио и расшифровка в журнале звонков.", true, nil
}
