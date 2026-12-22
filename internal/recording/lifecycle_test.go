package recording

import "testing"

func TestValidLifecycleTransitions(t *testing.T) {
	valid := [][2]string{
		{StatusCreated, StatusActive},
		{StatusActive, StatusPaused},
		{StatusActive, StatusStopping},
		{StatusPaused, StatusActive},
		{StatusPaused, StatusStopping},
		{StatusStopping, StatusStopped},
		{StatusStopped, StatusCompiling},
		{StatusStopped, StatusDeleted},
		{StatusCompiling, StatusCompiled},
		{StatusIncomplete, StatusCompiling},
		{StatusIncomplete, StatusDeleted},
		{StatusCompiled, StatusDeleted},
		{StatusFailed, StatusDeleted},
	}
	for _, tr := range valid {
		if !CanTransition(tr[0], tr[1]) {
			t.Fatalf("transition %s -> %s must be allowed", tr[0], tr[1])
		}
	}
}

func TestInvalidLifecycleTransitions(t *testing.T) {
	invalid := [][2]string{
		{StatusActive, StatusActive},
		{StatusStopped, StatusActive}, // a stopped recording cannot accept interactions again
		{StatusStopped, StatusStopped},
		{StatusCompiled, StatusActive},
		{StatusCompiled, StatusCompiling},
		{StatusDeleted, StatusActive},
		{StatusFailed, StatusActive},
		{StatusCreated, StatusStopped},
		{StatusPaused, StatusCompiled},
	}
	for _, tr := range invalid {
		if CanTransition(tr[0], tr[1]) {
			t.Fatalf("transition %s -> %s must be rejected", tr[0], tr[1])
		}
	}
}

func TestSequenceAssignmentIsMonotonic(t *testing.T) {
	a := &active{}
	first := a.NextSequence()
	second := a.NextSequence()
	third := a.NextSequence()
	if first != 1 || second != 2 || third != 3 {
		t.Fatalf("arrival-order sequences: %d, %d, %d", first, second, third)
	}
}
