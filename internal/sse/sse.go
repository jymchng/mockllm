// Package sse implements Server-Sent Events parsing shared by the recording
// capture pipeline and the streaming replay engine.
package sse

import (
	"encoding/json"
	"strings"
)

// Event is one parsed SSE event.
type Event struct {
	// Raw is the exact event text without the trailing blank line separator.
	Raw string
	// EventType is the SSE event name when present, otherwise derived from
	// the data payload, otherwise "message".
	EventType string
	// Data is the concatenated data line payload.
	Data string
	// ID is the SSE event id when present.
	ID string
}

// Extract splits complete events (terminated by a blank line) from buf and
// returns them together with the unconsumed remainder.
func Extract(buf string) ([]Event, string) {
	var events []Event
	for {
		idx, sepLen := findBoundary(buf)
		if idx < 0 {
			break
		}
		raw := buf[:idx]
		buf = buf[idx+sepLen:]
		if strings.TrimSpace(raw) == "" {
			continue
		}
		events = append(events, ParseEvent(raw))
	}
	return events, buf
}

// findBoundary locates the first event separator ("\n\n" or "\r\n\r\n").
func findBoundary(buf string) (int, int) {
	ln := strings.Index(buf, "\n\n")
	crlf := strings.Index(buf, "\r\n\r\n")
	switch {
	case ln < 0 && crlf < 0:
		return -1, 0
	case crlf < 0 || (ln >= 0 && ln < crlf):
		return ln, 2
	default:
		return crlf, 4
	}
}

// ParseEvent parses one raw SSE event block into an Event.
func ParseEvent(raw string) Event {
	ev := Event{Raw: raw}
	var dataLines []string
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSuffix(line, "\r")
		switch {
		case strings.HasPrefix(line, "data:"):
			dataLines = append(dataLines, strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
		case strings.HasPrefix(line, "event:"):
			ev.EventType = strings.TrimPrefix(strings.TrimPrefix(line, "event:"), " ")
		case strings.HasPrefix(line, "id:"):
			ev.ID = strings.TrimPrefix(strings.TrimPrefix(line, "id:"), " ")
		default:
			// Comment or unrecognized line; preserved verbatim in Raw.
		}
	}
	ev.Data = strings.Join(dataLines, "\n")
	if ev.EventType == "" {
		ev.EventType = DerivedEventType(ev.Data)
	}
	return ev
}

// DerivedEventType infers a semantic event type from an SSE data payload:
// OpenAI "[DONE]" markers, provider JSON "type" fields (Anthropic), or the
// OpenAI chunk "object" field. Returns "message" when nothing matches.
func DerivedEventType(data string) string {
	d := strings.TrimSpace(data)
	if d == "[DONE]" {
		return "[DONE]"
	}
	if d == "" {
		return "message"
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(d), &obj); err != nil {
		return "message"
	}
	if t, ok := obj["type"].(string); ok && t != "" {
		return t
	}
	if t, ok := obj["object"].(string); ok && t != "" {
		return t
	}
	return "message"
}
