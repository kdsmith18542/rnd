package events

import (
	"sync"
	"testing"
	"time"

	"github.com/kdsmith18542/rnd/internal/model"
)

func TestPublishSubscribeAndUnsubscribe(t *testing.T) {
	h := NewHub()
	ch, unsub := h.Subscribe()
	ch2, unsub2 := h.Subscribe()
	defer unsub2()

	h.Emit("status", "ses_1", "prj_1", map[string]any{"text": "hello"})
	for _, c := range []chan model.Event{ch, ch2} {
		select {
		case ev := <-c:
			if ev.Type != "status" || ev.SessionID != "ses_1" || ev.ProjectID != "prj_1" {
				t.Fatalf("unexpected event: %+v", ev)
			}
			if ev.Time.IsZero() {
				t.Fatal("event timestamp was not filled in")
			}
			if ev.Data["text"] != "hello" {
				t.Fatalf("event data = %v", ev.Data)
			}
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for event")
		}
	}

	unsub()
	unsub() // idempotent
	if _, ok := <-ch; ok {
		t.Fatal("channel should be closed after unsubscribe")
	}
	h.Emit("after-unsub", "", "", nil)
	select {
	case ev := <-ch2:
		if ev.Type != "after-unsub" {
			t.Fatalf("second subscriber got %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("second subscriber missed event after first unsubscribed")
	}
}

func TestSlowSubscriberDoesNotBlock(t *testing.T) {
	h := NewHub()
	ch, unsub := h.Subscribe()
	defer unsub()
	// Fill the subscriber buffer plus extra; Publish must drop rather than block.
	done := make(chan struct{})
	go func() {
		for i := 0; i < 600; i++ {
			h.Emit("burst", "", "", map[string]any{"i": i})
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Publish blocked on a slow subscriber")
	}
	count := 0
	for {
		select {
		case <-ch:
			count++
		default:
			if count == 0 || count > cap(ch) {
				t.Fatalf("received %d events, expected 1..%d", count, cap(ch))
			}
			return
		}
	}
}

func TestConcurrentPublishAndSubscribe(t *testing.T) {
	h := NewHub()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				h.Emit("tick", "", "", nil)
			}
		}()
	}
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				ch, unsub := h.Subscribe()
				select {
				case <-ch:
				default:
				}
				unsub()
				unsub()
			}
		}()
	}
	wg.Wait()
}
