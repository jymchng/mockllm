package sse

import (
	"testing"
)

func TestExtractLFEvents(t *testing.T) {
	buf := "data: {\"a\":1}\n\ndata: {\"a\":2}\n\ndata: {\"partial\""
	events, rest := Extract(buf)
	if len(events) != 2 {
		t.Fatalf("expected 2 complete events, got %d", len(events))
	}
	if rest != "data: {\"partial\"" {
		t.Fatalf("remainder mismatch: %q", rest)
	}
	if events[0].Data != `{"a":1}` {
		t.Fatalf("event data mismatch: %q", events[0].Data)
	}
}

func TestExtractCRLFEvents(t *testing.T) {
	buf := "event: delta\r\ndata: x\r\n\r\ndata: y\r\n\r\n"
	events, rest := Extract(buf)
	if len(events) != 2 || rest != "" {
		t.Fatalf("CRLF events: %d events, rest=%q", len(events), rest)
	}
	if events[0].EventType != "delta" {
		t.Fatalf("event: line must be honored, got %q", events[0].EventType)
	}
}

func TestDerivedEventType(t *testing.T) {
	if DerivedEventType("[DONE]") != "[DONE]" {
		t.Fatal("[DONE] must be detected")
	}
	if DerivedEventType(`{"type":"content_block_delta","delta":{}}`) != "content_block_delta" {
		t.Fatal("anthropic type field must be detected")
	}
	if DerivedEventType(`{"object":"chat.completion.chunk","choices":[]}`) != "chat.completion.chunk" {
		t.Fatal("openai object field must be detected")
	}
	if DerivedEventType("plain") != "message" {
		t.Fatal("unknown payload should be message")
	}
}

func TestParseEventMultipleDataLines(t *testing.T) {
	ev := ParseEvent("data: line1\ndata: line2\nid: 42")
	if ev.Data != "line1\nline2" {
		t.Fatalf("data lines must join: %q", ev.Data)
	}
	if ev.ID != "42" {
		t.Fatalf("id must be parsed: %q", ev.ID)
	}
}

func TestRawPreserved(t *testing.T) {
	raw := "data: {\"x\":1}"
	ev := ParseEvent(raw)
	if ev.Raw != raw {
		t.Fatalf("raw event text must be preserved verbatim")
	}
}
