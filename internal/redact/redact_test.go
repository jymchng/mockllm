package redact

import (
	"net/http"
	"strings"
	"testing"
)

func TestHeaderRedaction(t *testing.T) {
	rd := New([]string{"authorization", "x-api-key", "cookie"}, nil)
	h := http.Header{}
	h.Set("Authorization", "Bearer sk-secret")
	h.Set("X-API-KEY", "sk-123")
	h.Set("Content-Type", "application/json")
	out := rd.Headers(h)
	if out.Get("Authorization") != RedactedValue {
		t.Fatalf("authorization must be redacted, got %q", out.Get("Authorization"))
	}
	if out.Get("X-Api-Key") != RedactedValue {
		t.Fatalf("x-api-key must be redacted, got %q", out.Get("X-Api-Key"))
	}
	if out.Get("Content-Type") != "application/json" {
		t.Fatalf("other headers must be preserved")
	}
}

func TestJSONBodyRedaction(t *testing.T) {
	rd := New(nil, []string{"$.password", "$.user.access_token", "$.items[*].secret"})
	body := []byte(`{"password":"hunter2","user":{"access_token":"tok-value-42","name":"a"},"items":[{"secret":"s1","keep":1},{"secret":"s2","keep":2}]}`)
	out, changed := rd.JSON(body)
	if !changed {
		t.Fatal("expected redaction to change the body")
	}
	s := string(out)
	if strings.Contains(s, "hunter2") || strings.Contains(s, "tok-value-42") || strings.Contains(s, `"s1"`) {
		t.Fatalf("sensitive values must be replaced: %s", s)
	}
	if !strings.Contains(s, `"keep":1`) || !strings.Contains(s, `"keep":2`) {
		t.Fatalf("structure must be preserved: %s", s)
	}
	if !strings.Contains(s, RedactedValue) {
		t.Fatalf("redacted values must be present: %s", s)
	}
}

func TestJSONBodyRedactionNoMatch(t *testing.T) {
	rd := New(nil, []string{"$.password"})
	body := []byte(`{"other":1}`)
	out, changed := rd.JSON(body)
	if changed || string(out) != string(body) {
		t.Fatal("bodies without matches must be returned unchanged")
	}
}

func TestNonJSONBodyUntouched(t *testing.T) {
	rd := New(nil, []string{"$.password"})
	body := []byte("not json at all")
	out, changed := rd.JSON(body)
	if changed || string(out) != string(body) {
		t.Fatal("non-JSON bodies must be returned unchanged")
	}
}
