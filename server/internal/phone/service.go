package phone

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
)

type Options struct {
	Auto, Cloud bool
	Voice       VoiceConfig
}

type Service struct {
	Client  Client
	Journal Journal
	Options func() Options
	Changed func()

	mu        sync.Mutex
	ctx       context.Context
	job       *job
	attempted string
	last      string
}

type job struct {
	id      string
	cancel  context.CancelFunc
	done    chan struct{}
	handoff bool
}

var phoneNumber = regexp.MustCompile(`^\+?[0-9]{3,20}$`)

func (s *Service) Last() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.last
}

func (s *Service) setLast(text string) {
	s.mu.Lock()
	s.last = text
	s.mu.Unlock()
	if s.Changed != nil {
		s.Changed()
	}
}

func (s *Service) Run(ctx context.Context) {
	if s.Client.Socket == "" {
		return
	}
	s.mu.Lock()
	s.ctx = ctx
	s.mu.Unlock()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	var previous string
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		statusCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		status, err := s.Client.Status(statusCtx)
		cancel()
		var current string
		if err == nil {
			current = fmt.Sprint(status)
		}
		if current != previous && s.Changed != nil {
			s.Changed()
		}
		previous = current
		options := s.Options()
		if !options.Cloud {
			s.mu.Lock()
			if s.job != nil {
				s.job.cancel()
			}
			s.mu.Unlock()
		}
		if err != nil || !status.Connected || !status.AudioConfigured || !options.Auto || !options.Cloud {
			continue
		}
		if len(status.Calls) == 1 && status.Calls[0].State == "incoming" {
			s.startIncoming(status.Calls[0])
		}
	}
}

func (s *Service) acquire(ctx context.Context, id string) (*job, context.Context, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.job != nil || (id != "" && s.attempted == id) {
		return nil, nil, errors.New("звонок уже обрабатывается")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	current := &job{id: id, cancel: cancel, done: make(chan struct{})}
	s.job = current
	if id != "" {
		s.attempted = id
	}
	return current, ctx, nil
}

func (s *Service) release(current *job) {
	current.cancel()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.job = nil
	close(current.done)
}

func (s *Service) RuntimeContext() context.Context {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ctx
}

func (s *Service) StartOutgoing(number, purpose string) error {
	if err := ValidateDial(number, purpose); err != nil {
		return err
	}
	if err := s.voiceReady(); err != nil {
		return err
	}
	ctx := s.RuntimeContext()
	if ctx == nil {
		return errors.New("служба звонков не запущена")
	}
	current, jobCtx, err := s.acquire(ctx, "")
	if err != nil {
		return err
	}
	go func() {
		defer s.release(current)
		if err := s.talk(jobCtx, current, "outgoing", number, purpose, nil); err != nil {
			s.setLast(err.Error())
		}
	}()
	return nil
}

func ValidateDial(number, purpose string) error {
	if !phoneNumber.MatchString(number) || strings.TrimSpace(purpose) == "" || len([]rune(purpose)) > 1000 {
		return errors.New("укажите номер телефона и цель звонка до 1000 знаков")
	}
	return nil
}

func (s *Service) Outgoing(number, purpose string, authorized func() bool) error {
	if err := ValidateDial(number, purpose); err != nil {
		return err
	}
	ctx := s.RuntimeContext()
	if ctx == nil {
		return errors.New("служба звонков не запущена")
	}
	current, jobCtx, err := s.acquire(ctx, "")
	if err != nil {
		return err
	}
	defer s.release(current)
	err = s.talk(jobCtx, current, "outgoing", number, purpose, authorized)
	if err != nil {
		s.setLast(err.Error())
	}
	return err
}

func (s *Service) startIncoming(call Call) {
	current, ctx, err := s.acquire(s.RuntimeContext(), call.ID)
	if err != nil {
		return
	}
	go func() {
		defer s.release(current)
		if err := s.talk(ctx, current, "incoming", call.Number, "", nil); err != nil {
			s.setLast(err.Error())
		}
	}()
}

// TakeOver завершает голосовой сеанс и освобождает телефонный звук.
func (s *Service) TakeOver(ctx context.Context, id string) error {
	s.mu.Lock()
	current := s.job
	if current == nil || current.id != id {
		s.mu.Unlock()
		return nil
	}
	current.handoff = true
	current.cancel()
	s.mu.Unlock()
	select {
	case <-current.done:
		s.setLast("Разговор передан владельцу")
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Service) voiceReady() error {
	options := s.Options()
	if !options.Cloud {
		return errors.New("разрешите отправку звука звонков в OpenAI")
	}
	if options.Voice.Key == "" {
		return errors.New("настройте ключ OpenAI для звонков")
	}
	return nil
}

func (s *Service) talk(ctx context.Context, current *job, direction, number, purpose string, authorized func() bool) (result error) {
	if err := s.voiceReady(); err != nil {
		return err
	}
	status, err := s.Client.Status(ctx)
	if err != nil || !status.Connected || !status.AudioConfigured {
		return errors.New("подключите телефон и узлы звука HFP")
	}
	if direction == "outgoing" && len(status.Calls) != 0 {
		return errors.New("телефон уже занят")
	}
	if err := s.Client.CheckAudio(ctx); err != nil {
		return err
	}
	voice, err := ConnectVoice(ctx, s.Options().Voice, direction, purpose)
	if err != nil {
		return err
	}
	defer voice.Close()
	rec, err := s.Journal.Start(direction, number, purpose)
	if err != nil {
		return errors.New("журнал звонков недоступен")
	}
	started := false
	defer func() {
		if !started {
			rec.discard()
			return
		}
		if err := rec.Finish(); err != nil {
			result = errors.New("не удалось завершить сохранение записи звонка")
		} else if result == nil {
			s.setLast("Разговор сохранён в журнале звонков")
		}
	}()
	s.mu.Lock()
	id := current.id
	s.mu.Unlock()
	if !s.Options().Cloud || ctx.Err() != nil {
		return errors.New("голосовой вызов остановлен")
	}
	if direction == "incoming" {
		if !s.Options().Auto {
			return errors.New("включён ручной приём звонков")
		}
		if err := s.Client.Answer(ctx, id); err != nil {
			return err
		}
	} else {
		if authorized != nil && !authorized() {
			return errors.New("поручение изменилось до начала звонка")
		}
		id, err = s.Client.Dial(ctx, number)
		if err != nil {
			return err
		}
		s.mu.Lock()
		current.id = id
		s.mu.Unlock()
	}
	started = true
	defer func() {
		s.mu.Lock()
		handoff := current.handoff
		s.mu.Unlock()
		if handoff {
			return
		}
		// У освобожденного вызова команда безопасно отклоняется мостом.
		if result != nil || ctx.Err() != nil {
			endCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			_ = s.Client.Hangup(endCtx, id)
		}
	}()
	s.setLast("Вызов начат")
	if err := s.waitActive(ctx, id); err != nil {
		return err
	}
	audio, err := s.Client.Stream(ctx, id)
	if err != nil {
		return err
	}
	s.setLast("Сёма говорит и записывает разговор")
	if err := voice.Talk(ctx, audio, rec); errors.Is(err, errVoiceFinished) {
		endCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		return s.Client.Hangup(endCtx, id)
	} else if err != nil {
		return errors.New("голосовой разговор прерван")
	}
	if ctx.Err() != nil {
		s.mu.Lock()
		handoff := current.handoff
		s.mu.Unlock()
		if !handoff {
			return errors.New("голосовой разговор остановлен")
		}
	}
	check, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if ctx.Err() == nil {
		status, err := s.Client.Status(check)
		if err != nil || !status.Connected {
			return errors.New("связь с телефоном потеряна, запись сохранена в журнале")
		}
		for _, call := range status.Calls {
			if call.ID == id {
				return errors.New("звук звонка прерван, запись сохранена в журнале")
			}
		}
	}
	return nil
}

func (s *Service) waitActive(ctx context.Context, id string) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	for {
		status, err := s.Client.Status(ctx)
		if err != nil || !status.Connected {
			return errors.New("связь с телефоном потеряна")
		}
		present := false
		for _, call := range status.Calls {
			if call.ID == id {
				present = true
				if call.State == "active" {
					return nil
				}
			}
		}
		if !present {
			return errors.New("вызов завершился до начала разговора")
		}
		select {
		case <-ctx.Done():
			return errors.New("телефон не подтвердил начало разговора")
		case <-time.After(500 * time.Millisecond):
		}
	}
}
