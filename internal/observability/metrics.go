package observability

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
)

// Metric names exposed on /metrics (Prometheus text exposition format).
const (
	MetricHTTPRequestsTotal      = "mockllm_http_requests_total"
	MetricHTTPRequestDuration    = "mockllm_http_request_duration_seconds"
	MetricRecordingsActive       = "mockllm_recordings_active"
	MetricRecordedInteractions   = "mockllm_recorded_interactions_total"
	MetricRecordingCaptureErrors = "mockllm_recording_capture_errors_total"
	MetricTranscriptsTotal       = "mockllm_transcripts_total"
	MetricReplayRequests         = "mockllm_replay_requests_total"
	MetricReplayMismatches       = "mockllm_replay_mismatches_total"
	MetricReplayDuration         = "mockllm_replay_duration_seconds"
	MetricStreamEvents           = "mockllm_stream_events_total"
	MetricStorageErrors          = "mockllm_storage_errors_total"
)

var defaultBuckets = []float64{0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}

type series struct {
	labels map[string]string
	value  float64
	hist   *histData
}

type histData struct {
	bounds []float64
	counts []uint64
	sum    float64
	count  uint64
}

type metricDef struct {
	kind string // counter | gauge | histogram
	help string
	data map[string]*series
}

// Metrics is a small labeled metrics registry rendering the Prometheus text
// exposition format without external dependencies.
type Metrics struct {
	mu      sync.Mutex
	enabled bool
	defs    map[string]*metricDef
}

// NewMetrics creates the registry and pre-registers the standard metrics.
func NewMetrics(enabled bool) *Metrics {
	m := &Metrics{enabled: enabled, defs: map[string]*metricDef{}}
	m.define(MetricHTTPRequestsTotal, "counter", "Total HTTP requests handled by MockLLM.")
	m.define(MetricHTTPRequestDuration, "histogram", "HTTP request duration in seconds.")
	m.define(MetricRecordingsActive, "gauge", "Currently active recording sessions.")
	m.define(MetricRecordedInteractions, "counter", "Total recorded interactions persisted.")
	m.define(MetricRecordingCaptureErrors, "counter", "Total recording capture/persistence errors.")
	m.define(MetricTranscriptsTotal, "counter", "Total transcripts registered.")
	m.define(MetricReplayRequests, "counter", "Total replay requests handled.")
	m.define(MetricReplayMismatches, "counter", "Total replay mismatches returned.")
	m.define(MetricReplayDuration, "histogram", "Replay matching and execution duration in seconds.")
	m.define(MetricStreamEvents, "counter", "Total stream events captured or replayed.")
	m.define(MetricStorageErrors, "counter", "Total storage layer errors.")
	return m
}

func (m *Metrics) define(name, kind, help string) {
	m.defs[name] = &metricDef{kind: kind, help: help, data: map[string]*series{}}
}

func (m *Metrics) key(labels map[string]string) string {
	keys := make([]string, 0, len(labels))
	for k := range labels {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var sb strings.Builder
	for _, k := range keys {
		fmt.Fprintf(&sb, "%s=%q,", k, labels[k])
	}
	return sb.String()
}

func (m *Metrics) series(name string, labels map[string]string) *series {
	def, ok := m.defs[name]
	if !ok {
		return nil
	}
	k := m.key(labels)
	s, ok := def.data[k]
	if !ok {
		s = &series{labels: labels}
		def.data[k] = s
	}
	return s
}

// Inc increments a counter by 1.
func (m *Metrics) Inc(name string, labels map[string]string) { m.Add(name, 1, labels) }

// Add increments a counter by v.
func (m *Metrics) Add(name string, v float64, labels map[string]string) {
	if !m.enabled {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if s := m.series(name, labels); s != nil {
		s.value += v
	}
}

// Set assigns a gauge value.
func (m *Metrics) Set(name string, v float64, labels map[string]string) {
	if !m.enabled {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if s := m.series(name, labels); s != nil {
		s.value = v
	}
}

// Observe records a histogram observation.
func (m *Metrics) Observe(name string, v float64, labels map[string]string) {
	if !m.enabled {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.series(name, labels)
	if s == nil {
		return
	}
	if s.hist == nil {
		s.hist = &histData{bounds: defaultBuckets, counts: make([]uint64, len(defaultBuckets)+1)}
	}
	idx := len(s.hist.bounds)
	for i, b := range s.hist.bounds {
		if v <= b {
			idx = i
			break
		}
	}
	s.hist.counts[idx]++
	s.hist.sum += v
	s.hist.count++
}

func renderLabels(labels map[string]string, extra map[string]string) string {
	all := map[string]string{}
	for k, v := range labels {
		all[k] = v
	}
	for k, v := range extra {
		all[k] = v
	}
	if len(all) == 0 {
		return ""
	}
	keys := make([]string, 0, len(all))
	for k := range all {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%q", k, escapeLabel(all[k])))
	}
	return "{" + strings.Join(parts, ",") + "}"
}

func escapeLabel(v string) string {
	v = strings.ReplaceAll(v, `\`, `\\`)
	v = strings.ReplaceAll(v, `"`, `\"`)
	v = strings.ReplaceAll(v, "\n", `\n`)
	return v
}

func (m *Metrics) render() string {
	var sb strings.Builder
	names := make([]string, 0, len(m.defs))
	for n := range m.defs {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		def := m.defs[name]
		keys := make([]string, 0, len(def.data))
		for k := range def.data {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		fmt.Fprintf(&sb, "# HELP %s %s\n# TYPE %s %s\n", name, def.help, name, def.kind)
		for _, k := range keys {
			s := def.data[k]
			switch def.kind {
			case "counter", "gauge":
				fmt.Fprintf(&sb, "%s%s %v\n", name, renderLabels(s.labels, nil), s.value)
			case "histogram":
				h := s.hist
				if h == nil {
					continue
				}
				cum := uint64(0)
				for i, b := range h.bounds {
					cum = h.counts[i]
					fmt.Fprintf(&sb, "%s_bucket%s %v\n", name, renderLabels(s.labels, map[string]string{"le": trimFloat(b)}), float64(cum))
				}
				fmt.Fprintf(&sb, "%s_bucket%s %v\n", name, renderLabels(s.labels, map[string]string{"le": "+Inf"}), float64(h.count))
				fmt.Fprintf(&sb, "%s_sum%s %v\n", name, renderLabels(s.labels, nil), h.sum)
				fmt.Fprintf(&sb, "%s_count%s %v\n", name, renderLabels(s.labels, nil), float64(h.count))
			}
		}
	}
	return sb.String()
}

func trimFloat(f float64) string {
	s := fmt.Sprintf("%g", f)
	return s
}

// Handler serves the Prometheus text exposition of the registry.
func (m *Metrics) Handler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		if !m.enabled {
			w.WriteHeader(http.StatusOK)
			return
		}
		m.mu.Lock()
		body := m.render()
		m.mu.Unlock()
		_, _ = w.Write([]byte(body))
	}
}
