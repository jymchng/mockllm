package recording

import (
	"sync/atomic"

	"github.com/mockllm/mockllm/internal/storage"
)

// active is the in-memory runtime state of a live recording session.
// Sequence numbers represent arrival order (PRD section 19.2): they are
// assigned when a request enters the recording pipeline, not when it
// completes.
type active struct {
	rec      *storage.Recording
	settings CaptureSettings

	seq           atomic.Int64
	persisted     atomic.Int64
	captureErrors atomic.Int64
}

// markPersisted advances the highest persisted sequence (max via CAS).
func (a *active) markPersisted(seq int64) {
	for {
		cur := a.persisted.Load()
		if seq <= cur {
			return
		}
		if a.persisted.CompareAndSwap(cur, seq) {
			return
		}
	}
}

// AssignedSequences returns the number of sequences handed out so far.
func (a *active) AssignedSequences() int64 { return a.seq.Load() }

// PersistedSequences returns the highest persisted sequence.
func (a *active) PersistedSequences() int64 { return a.persisted.Load() }

func (a *active) nextSequence() int64 { return a.seq.Add(1) }

// Recording returns a snapshot of the persisted recording row.
func (a *active) Recording() *storage.Recording { return a.snapshot() }

// Settings returns the resolved capture settings.
func (a *active) Settings() CaptureSettings { return a.settings }

// NextSequence assigns the next arrival-order sequence number.
func (a *active) NextSequence() int64 { return a.nextSequence() }

// snapshot returns a copy of the persisted recording row.
func (a *active) snapshot() *storage.Recording {
	out := *a.rec
	return &out
}
