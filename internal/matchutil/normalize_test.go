package matchutil

import (
	"net/http"
	"testing"
)

func TestCanonicalRequestHashStable(t *testing.T) {
	h := http.Header{}
	h.Set("Authorization", "Bearer secret")
	h.Set("X-Api-Key", "sk-123")
	h.Set("Content-Type", "application/json")
	n := NewNormalizer(nil, nil)
	a := n.CanonicalRequest("openai", "POST", "/v1/chat/completions", "a=1&b=2", h, []byte(`{"model":"gpt-4o-mini","messages":[{"role":"user","content":"hi"}]}`))
	b := n.CanonicalRequest("openai", "post", "/v1/chat/completions", "b=2&a=1", h, []byte(`{ "messages": [ { "role": "user", "content": "hi" } ], "model": "gpt-4o-mini" }`))
	ha, err := n.Hash(a)
	if err != nil {
		t.Fatal(err)
	}
	hb, err := n.Hash(b)
	if err != nil {
		t.Fatal(err)
	}
	if ha != hb {
		t.Fatalf("expected identical hashes for semantically identical requests:\n%s\n%s", ha, hb)
	}
}

func TestCanonicalRequestExcludesVolatileHeaders(t *testing.T) {
	n := NewNormalizer(nil, nil)
	h1 := http.Header{}
	h1.Set("X-Request-Id", "req-1")
	h1.Set("User-Agent", "agent/1")
	h1.Set("Content-Type", "application/json")
	h2 := http.Header{}
	h2.Set("X-Request-Id", "req-2")
	h2.Set("User-Agent", "agent/2")
	h2.Set("Content-Type", "application/json")
	a, _ := n.Hash(n.CanonicalRequest("openai", "POST", "/v1/x", "", h1, nil))
	b, _ := n.Hash(n.CanonicalRequest("openai", "POST", "/v1/x", "", h2, nil))
	if a != b {
		t.Fatalf("volatile headers must be excluded from matching: %s vs %s", a, b)
	}
}

func TestNormalizedModeIgnoresConfiguredPaths(t *testing.T) {
	strict := NewNormalizer(nil, nil)
	norm := NewNormalizer([]string{"x-custom-id"}, []string{"$.metadata.request_id", "$.messages[*].id"})
	body := []byte(`{"metadata":{"request_id":"r-1"},"messages":[{"role":"user","content":"hello","id":"m-1"}]}`)

	canonS := strict.CanonicalRequest("openai", "POST", "/v1/c", "", nil, body)
	canonN := norm.CanonicalRequest("openai", "POST", "/v1/c", "", nil, body)

	body2 := []byte(`{"metadata":{"request_id":"r-999"},"messages":[{"role":"user","content":"hello","id":"m-999"}]}`)
	canonN2 := norm.CanonicalRequest("openai", "POST", "/v1/c", "", nil, body2)

	h1, _ := norm.Hash(canonN)
	h2, _ := norm.Hash(canonN2)
	if h1 != h2 {
		t.Fatalf("normalized mode should ignore configured JSON paths")
	}
	hs1, _ := strict.Hash(canonS)
	hs2, _ := strict.Hash(strict.CanonicalRequest("openai", "POST", "/v1/c", "", nil, body2))
	if hs1 == hs2 {
		t.Fatalf("strict mode should still see the changed fields")
	}
}

func TestCanonicalFromStoredAppliesExtras(t *testing.T) {
	norm := NewNormalizer([]string{"x-request-id"}, []string{"$.metadata.request_id"})
	strict := NewNormalizer(nil, nil)
	raw := []byte(`{"metadata":{"request_id":"r-1"},"prompt":"hi"}`)
	incoming := norm.CanonicalRequest("openai", "POST", "/p", "", http.Header{}, raw)

	// Stored form is compiled with the strict normalizer (builtin
	// exclusions only), exactly like transcript compilation does.
	stored := strict.CanonicalRequest("openai", "POST", "/p", "", http.Header{}, raw)
	fromStored := norm.CanonicalFromStored(stored)

	h1, _ := norm.Hash(incoming)
	h2, _ := norm.Hash(fromStored)
	if h1 != h2 {
		t.Fatalf("stored and incoming canonicalization must agree under extras")
	}
}

func TestCanonicalBodyForms(t *testing.T) {
	if CanonicalBody(nil) != nil {
		t.Fatal("empty body must canonicalize to nil")
	}
	v := CanonicalBody([]byte(`{"a":1}`))
	m, ok := v.(map[string]any)
	if !ok || m["a"] != float64(1) {
		t.Fatalf("JSON body should parse: %#v", v)
	}
	if s, ok := CanonicalBody([]byte("plain text")).(string); !ok || s != "plain text" {
		t.Fatalf("UTF-8 body should stay a string: %#v", v)
	}
	bin := CanonicalBody([]byte{0x00, 0x01, 0x02})
	if _, ok := bin.(map[string]string); !ok {
		t.Fatalf("binary body should wrap base64: %#v", bin)
	}
}

func TestParseJSONPath(t *testing.T) {
	cases := map[string][]string{
		"":                {},
		"$":               {},
		"$.metadata.id":   {"metadata", "id"},
		"$.items[*].x":    {"items", "[]", "x"},
		"$.a.b[*].c.d[*]": {"a", "b", "[]", "c", "d", "[]"},
	}
	for in, want := range cases {
		got := ParseJSONPath(in)
		if len(got) != len(want) {
			t.Fatalf("ParseJSONPath(%q) = %v, want %v", in, got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("ParseJSONPath(%q)[%d] = %q, want %q", in, i, got[i], want[i])
			}
		}
	}
}

func TestHashBytes(t *testing.T) {
	if HashBytes([]byte("abc")) != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Fatal("sha256 digest mismatch")
	}
}
