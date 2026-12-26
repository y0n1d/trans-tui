package core

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/y0n1d/trans-tui/internal/translator"
)

func TestServiceTranslateWithHooksOrdersStartAndSuppressesStaleFinish(t *testing.T) {
	startedA := make(chan struct{})
	releaseA := make(chan struct{})

	svc := NewService(translateFunc(func(ctx context.Context, req translator.TranslationRequest) (translator.TranslationResult, error) {
		if req.Text == "A" {
			close(startedA)
			// Ignore ctx cancellation to simulate a provider call that had
			// already returned just as B superseded it.
			<-releaseA
			return translator.TranslationResult{Translation: "A-result", Provider: "fake"}, nil
		}
		return translator.TranslationResult{Translation: "B-result", Provider: "fake"}, nil
	}))

	type event struct {
		kind    string
		id      string
		current bool
	}
	var events []event

	doneA := make(chan struct{})
	go func() {
		defer close(doneA)
		res, err := svc.TranslateWithHooks(context.Background(), translator.TranslationRequest{
			Text:       "A",
			SourceLang: "auto",
			TargetLang: "auto",
		}, TranslateHooks{
			OnStart: func() {
				events = append(events, event{kind: "start", id: "A"})
			},
			OnFinish: func(_ translator.TranslationResult, _ error, current bool) {
				events = append(events, event{kind: "finish", id: "A", current: current})
			},
		})
		if err != nil {
			t.Errorf("A unexpected err: %v", err)
		}
		if res.Translation != "A-result" {
			t.Errorf("A translation = %q, want %q", res.Translation, "A-result")
		}
	}()

	waitSignal(t, startedA, "A to enter provider")

	resB, errB := svc.TranslateWithHooks(context.Background(), translator.TranslationRequest{
		Text:       "B",
		SourceLang: "auto",
		TargetLang: "auto",
	}, TranslateHooks{
		OnStart: func() {
			events = append(events, event{kind: "start", id: "B"})
		},
		OnFinish: func(_ translator.TranslationResult, _ error, current bool) {
			events = append(events, event{kind: "finish", id: "B", current: current})
		},
	})
	if errB != nil {
		t.Fatalf("B unexpected err: %v", errB)
	}
	if resB.Translation != "B-result" {
		t.Errorf("B translation = %q, want %q", resB.Translation, "B-result")
	}

	close(releaseA)
	waitSignal(t, doneA, "A to complete")

	want := []event{
		{kind: "start", id: "A"},
		{kind: "start", id: "B"},
		{kind: "finish", id: "B", current: true},
		{kind: "finish", id: "A", current: false},
	}
	if len(events) != len(want) {
		t.Fatalf("events = %+v, want %+v", events, want)
	}
	for i := range want {
		if events[i] != want[i] {
			t.Errorf("events[%d] = %+v, want %+v", i, events[i], want[i])
		}
	}
}

func TestServiceTranslateWithHooksConcurrentInvariant(t *testing.T) {
	svc := NewService(translateFunc(func(ctx context.Context, req translator.TranslationRequest) (translator.TranslationResult, error) {
		select {
		case <-time.After(2 * time.Millisecond):
			return translator.TranslationResult{Translation: req.Text, Provider: "fake"}, nil
		case <-ctx.Done():
			return translator.TranslationResult{}, ctx.Err()
		}
	}))

	type event struct {
		kind    string
		id      int
		current bool
		err     error
	}
	var events []event

	const n = 32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		id := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, _ = svc.TranslateWithHooks(context.Background(), translator.TranslationRequest{
				Text:       "hello",
				SourceLang: "auto",
				TargetLang: "auto",
			}, TranslateHooks{
				OnStart: func() {
					events = append(events, event{kind: "start", id: id})
				},
				OnFinish: func(_ translator.TranslationResult, err error, current bool) {
					events = append(events, event{kind: "finish", id: id, current: current, err: err})
				},
			})
		}()
	}
	close(start)
	wg.Wait()

	activeID := -1
	startCount := 0
	for i, ev := range events {
		switch ev.kind {
		case "start":
			startCount++
			activeID = ev.id
		case "finish":
			if ev.current && ev.id != activeID {
				t.Fatalf("event[%d]: finish(id=%d, current=true) after start(id=%d)", i, ev.id, activeID)
			}
			if ev.current && errors.Is(ev.err, ErrSuperseded) {
				t.Fatalf("event[%d]: finish(id=%d) reported current=true with ErrSuperseded", i, ev.id)
			}
		}
	}
	if startCount != n {
		t.Fatalf("startCount = %d, want %d", startCount, n)
	}
}
