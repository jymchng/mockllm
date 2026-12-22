package memstore

import (
	"context"
	"sync"
	"testing"

	"github.com/mockllm/mockllm/internal/storage"
	"github.com/mockllm/mockllm/internal/transcript"
)

func newSession(t *testing.T) (*Store, *storage.ReplaySession) {
	t.Helper()
	s := New()
	sess := &storage.ReplaySession{
		ID:           "sess_test",
		TranscriptID: "tr_test",
		Status:       transcript.SessionStatusActive,
	}
	if err := s.CreateSession(context.Background(), sess); err != nil {
		t.Fatal(err)
	}
	return s, sess
}

func TestCompareAndSwapCursorBasic(t *testing.T) {
	s, _ := newSession(t)
	ctx := context.Background()

	ok, err := s.CompareAndSwapCursor(ctx, "sess_test", 0, 1)
	if err != nil || !ok {
		t.Fatalf("first CAS must succeed: ok=%v err=%v", ok, err)
	}
	ok, err = s.CompareAndSwapCursor(ctx, "sess_test", 0, 2)
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatal("stale CAS must fail")
	}
	sess, _ := s.GetSession(ctx, "sess_test")
	if sess.Cursor != 1 {
		t.Fatalf("cursor = %d, want 1", sess.Cursor)
	}
}

func TestCompareAndSwapCursorConcurrent(t *testing.T) {
	s, _ := newSession(t)
	ctx := context.Background()

	const workers = 16
	var mu sync.Mutex
	successes := 0
	seen := map[int64]int64{}

	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				sess, err := s.GetSession(ctx, "sess_test")
				if err != nil {
					t.Error(err)
					return
				}
				ok, err := s.CompareAndSwapCursor(ctx, "sess_test", sess.Cursor, sess.Cursor+1)
				if err != nil {
					t.Error(err)
					return
				}
				if ok {
					mu.Lock()
					successes++
					seen[sess.Cursor]++
					mu.Unlock()
					return
				}
			}
		}()
	}
	wg.Wait()

	if successes != workers {
		t.Fatalf("each worker must advance the cursor exactly once: %d", successes)
	}
	for cursor, count := range seen {
		if count != 1 {
			t.Fatalf("cursor value %d consumed %d times; must be exactly once", cursor, count)
		}
	}
	sess, _ := s.GetSession(ctx, "sess_test")
	if sess.Cursor != workers {
		t.Fatalf("final cursor = %d, want %d", sess.Cursor, workers)
	}
}

func TestRecordingCRUD(t *testing.T) {
	s := New()
	ctx := context.Background()
	rec := &storage.Recording{ID: "rec_1", Name: "n", Status: "active", Providers: []string{"openai"}}
	if err := s.CreateRecording(ctx, rec); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetRecording(ctx, "rec_1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "n" || got.Providers[0] != "openai" {
		t.Fatalf("roundtrip mismatch: %+v", got)
	}
	got.Status = "stopped"
	if err := s.UpdateRecording(ctx, got); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteRecording(ctx, "rec_1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetRecording(ctx, "rec_1"); err != storage.ErrNotFound {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

func TestMarkActiveRecordingsIncomplete(t *testing.T) {
	s := New()
	ctx := context.Background()
	_ = s.CreateRecording(ctx, &storage.Recording{ID: "rec_a", Status: "active"})
	_ = s.CreateRecording(ctx, &storage.Recording{ID: "rec_b", Status: "stopped"})
	if err := s.MarkActiveRecordingsIncomplete(ctx, "interrupted"); err != nil {
		t.Fatal(err)
	}
	a, _ := s.GetRecording(ctx, "rec_a")
	if a.Status != "incomplete" {
		t.Fatalf("active recording must become incomplete, got %s", a.Status)
	}
	b, _ := s.GetRecording(ctx, "rec_b")
	if b.Status != "stopped" {
		t.Fatalf("stopped recording must be untouched, got %s", b.Status)
	}
}
