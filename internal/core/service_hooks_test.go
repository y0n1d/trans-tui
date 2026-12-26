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
		seq     uint64
		current bool
	}
	var mu sync.Mutex
	var events []event
	record := func(ev event) {
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
	}

	doneA := make(chan struct{})
	go func() {
		defer close(doneA)
		res, err := svc.TranslateWithHooks(context.Background(), translator.TranslationRequest{
			Text:       "A",
			SourceLang: "auto",
			TargetLang: "auto",
		}, TranslateHooks{
			OnStart: func(seq uint64) {
				record(event{kind: "start", id: "A", seq: seq})
			},
			OnFinish: func(seq uint64, _ translator.TranslationResult, _ error, current bool) {
				record(event{kind: "finish", id: "A", seq: seq, current: current})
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
		OnStart: func(seq uint64) {
			record(event{kind: "start", id: "B", seq: seq})
		},
		OnFinish: func(seq uint64, _ translator.TranslationResult, _ error, current bool) {
			record(event{kind: "finish", id: "B", seq: seq, current: current})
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
		{kind: "start", id: "A", seq: 1},
		{kind: "start", id: "B", seq: 2},
		{kind: "finish", id: "B", seq: 2, current: true},
		{kind: "finish", id: "A", seq: 1, current: false},
	}
	mu.Lock()
	defer mu.Unlock()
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
		seq     uint64
		current bool
		err     error
	}
	var mu sync.Mutex
	var events []event
	record := func(ev event) {
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
	}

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
				OnStart: func(seq uint64) {
					record(event{kind: "start", id: id, seq: seq})
				},
				OnFinish: func(seq uint64, _ translator.TranslationResult, err error, current bool) {
					record(event{kind: "finish", id: id, seq: seq, current: current, err: err})
				},
			})
		}()
	}
	close(start)
	wg.Wait()

	seenStart := make(map[uint64]int, n)
	seenFinish := make(map[uint64]event, n)
	for i, ev := range events {
		switch ev.kind {
		case "start":
			if ev.seq == 0 || ev.seq > n {
				t.Fatalf("event[%d]: start seq=%d out of [1,%d]", i, ev.seq, n)
			}
			if _, dup := seenStart[ev.seq]; dup {
				t.Fatalf("event[%d]: duplicate start seq=%d", i, ev.seq)
			}
			seenStart[ev.seq] = ev.id
		case "finish":
			if startID, ok := seenStart[ev.seq]; !ok || startID != ev.id {
				t.Fatalf("event[%d]: finish(seq=%d, id=%d) before matching start", i, ev.seq, ev.id)
			}
			if ev.current && errors.Is(ev.err, ErrSuperseded) {
				t.Fatalf("event[%d]: finish(seq=%d, id=%d) reported current=true with ErrSuperseded", i, ev.seq, ev.id)
			}
			seenFinish[ev.seq] = ev
		}
	}
	if len(seenStart) != n {
		t.Fatalf("unique start seqs = %d, want %d", len(seenStart), n)
	}
	finalEv, ok := seenFinish[n]
	if !ok || !finalEv.current || finalEv.err != nil {
		t.Fatalf("final seq=%d finish = %+v (ok=%v), want current=true err=nil", n, finalEv, ok)
	}
}

// TestServiceTranslateWithHooksRunsCallbacksOutsideMutex proves that neither
// OnStart nor OnFinish holds Service.mu: a blocking OnStart never stalls a
// superseding Translate call, and re-entering Service from OnStart or OnFinish
// never self-deadlocks.
func TestServiceTranslateWithHooksRunsCallbacksOutsideMutex(t *testing.T) {
	t.Run("blocking OnStart does not stall concurrent Translate", func(t *testing.T) {
		svc := NewService(translateFunc(func(ctx context.Context, req translator.TranslationRequest) (translator.TranslationResult, error) {
			return translator.TranslationResult{Translation: "tx:" + req.Text, Provider: "fake"}, nil
		}))

		inOnStart := make(chan uint64, 1)
		releaseOnStart := make(chan struct{})
		finishA := make(chan struct {
			seq     uint64
			err     error
			current bool
		}, 1)

		go func() {
			_, _ = svc.TranslateWithHooks(context.Background(), translator.TranslationRequest{
				Text:       "A",
				SourceLang: "en",
				TargetLang: "zh",
			}, TranslateHooks{
				OnStart: func(seq uint64) {
					inOnStart <- seq
					<-releaseOnStart
				},
				OnFinish: func(seq uint64, _ translator.TranslationResult, err error, current bool) {
					finishA <- struct {
						seq     uint64
						err     error
						current bool
					}{seq: seq, err: err, current: current}
				},
			})
		}()

		var seqA uint64
		select {
		case seqA = <-inOnStart:
		case <-time.After(testWaitTimeout):
			t.Fatal("timed out waiting for A OnStart")
		}
		if seqA != 1 {
			t.Fatalf("A seq = %d, want 1", seqA)
		}

		// While A is blocked inside OnStart, B must be able to acquire Service.mu,
		// supersede A, and finish without blocking.
		bDone := make(chan error, 1)
		var seqB uint64
		go func() {
			res, err := svc.TranslateWithHooks(context.Background(), translator.TranslationRequest{
				Text:       "B",
				SourceLang: "en",
				TargetLang: "zh",
			}, TranslateHooks{
				OnStart: func(seq uint64) { seqB = seq },
			})
			if err == nil && res.Translation != "tx:B" {
				err = errors.New("unexpected translation: " + res.Translation)
			}
			bDone <- err
		}()

		if err := waitErr(t, bDone, "B to finish while A is blocked in OnStart"); err != nil {
			close(releaseOnStart)
			t.Fatalf("B failed while A blocked in OnStart: %v", err)
		}
		if seqB != 2 {
			t.Errorf("B seq = %d, want 2", seqB)
		}

		close(releaseOnStart)
		select {
		case got := <-finishA:
			if got.seq != 1 {
				t.Errorf("A finish seq = %d, want 1", got.seq)
			}
			if got.current {
				t.Error("A must report current=false after being superseded during OnStart")
			}
			if !errors.Is(got.err, ErrSuperseded) {
				t.Errorf("A err = %v, want ErrSuperseded", got.err)
			}
		case <-time.After(testWaitTimeout):
			t.Fatal("timed out waiting for A OnFinish")
		}
	})

	t.Run("re-entrant Translate inside OnFinish does not deadlock", func(t *testing.T) {
		svc := NewService(translateFunc(func(ctx context.Context, req translator.TranslationRequest) (translator.TranslationResult, error) {
			return translator.TranslationResult{Translation: "tx:" + req.Text, Provider: "fake"}, nil
		}))

		reentrantDone := make(chan error, 1)
		var reentrantSeq uint64

		_, err := svc.TranslateWithHooks(context.Background(), translator.TranslationRequest{
			Text:       "A",
			SourceLang: "en",
			TargetLang: "zh",
		}, TranslateHooks{
			OnFinish: func(seq uint64, _ translator.TranslationResult, _ error, current bool) {
				if seq != 1 || !current {
					t.Errorf("A OnFinish got seq=%d current=%v, want seq=1 current=true", seq, current)
				}
				res, err := svc.TranslateWithHooks(context.Background(), translator.TranslationRequest{
					Text:       "B",
					SourceLang: "en",
					TargetLang: "zh",
				}, TranslateHooks{
					OnStart: func(s uint64) { reentrantSeq = s },
				})
				if err == nil && res.Translation != "tx:B" {
					err = errors.New("unexpected translation: " + res.Translation)
				}
				reentrantDone <- err
			},
		})
		if err != nil {
			t.Fatalf("A TranslateWithHooks failed: %v", err)
		}
		if err := waitErr(t, reentrantDone, "re-entrant Translate inside OnFinish"); err != nil {
			t.Fatalf("re-entrant Translate failed: %v", err)
		}
		if reentrantSeq != 2 {
			t.Errorf("re-entrant seq = %d, want 2", reentrantSeq)
		}
	})
}
