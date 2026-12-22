package transcript

import (
	"testing"
)

func validTranscript() *Canonical {
	return &Canonical{
		Version: CanonicalVersion,
		ID:      "tr_test",
		Name:    "test",
		Interactions: []CanonicalInteraction{
			{
				Sequence: 1, Provider: "openai", Method: "POST", Path: "/v1/x",
				Request:  CanonicalRequest{Headers: map[string][]string{}, Body: map[string]any{"model": "gpt-4o-mini"}},
				Response: CanonicalResponse{Status: 200, Headers: map[string][]string{}, Body: map[string]any{"ok": true}},
			},
		},
	}
}

func TestValidateAcceptsGoodTranscript(t *testing.T) {
	if aerr := Validate(validTranscript()); aerr != nil {
		t.Fatalf("valid transcript rejected: %v", aerr)
	}
}

func TestValidateRejectsBadVersion(t *testing.T) {
	c := validTranscript()
	c.Version = "9.9"
	if aerr := Validate(c); aerr == nil {
		t.Fatal("unknown version must be rejected")
	}
}

func TestValidateRejectsMissingName(t *testing.T) {
	c := validTranscript()
	c.Name = ""
	if aerr := Validate(c); aerr == nil {
		t.Fatal("missing name must be rejected")
	}
}

func TestValidateRejectsNonIncreasingSequences(t *testing.T) {
	c := validTranscript()
	c.Interactions = append(c.Interactions, CanonicalInteraction{
		Sequence: 1, Provider: "openai", Method: "POST", Path: "/v1/y",
		Response: CanonicalResponse{Status: 200},
	})
	if aerr := Validate(c); aerr == nil {
		t.Fatal("duplicate sequences must be rejected")
	}
}

func TestValidateRejectsMissingResponse(t *testing.T) {
	c := validTranscript()
	c.Interactions[0].Response.Status = 0
	if aerr := Validate(c); aerr == nil {
		t.Fatal("missing response status must be rejected")
	}
}

func TestReplayability(t *testing.T) {
	ok, reasons := Replayability(validTranscript())
	if !ok || len(reasons) != 0 {
		t.Fatalf("transcript should be replayable: %v", reasons)
	}

	c := validTranscript()
	c.Interactions[0].Streaming = true
	ok, reasons = Replayability(c)
	if ok {
		t.Fatal("streaming interaction without events must not be replayable")
	}
	if len(reasons) == 0 {
		t.Fatal("replayability reasons must be reported")
	}
}

func TestSortInteractions(t *testing.T) {
	c := validTranscript()
	c.Interactions = append(c.Interactions, CanonicalInteraction{
		Sequence: 0, Provider: "openai", Method: "GET", Path: "/v1/models",
		Response: CanonicalResponse{Status: 200},
	})
	SortInteractions(c.Interactions)
	if c.Interactions[0].Sequence != 0 || c.Interactions[1].Sequence != 1 {
		t.Fatal("interactions must sort by sequence")
	}
}
