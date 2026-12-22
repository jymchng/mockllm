package proxy

import (
	"net/http"
	"time"

	"github.com/mockllm/mockllm/internal/config"
)

// NewClients builds one HTTP client per configured provider. The transport
// uses ResponseHeaderTimeout instead of an overall Client.Timeout so that
// long-lived streaming responses are never killed mid-stream.
func NewClients(cfg *config.Config) map[string]*http.Client {
	clients := make(map[string]*http.Client, len(cfg.Providers))
	for name, pc := range cfg.Providers {
		t := http.DefaultTransport.(*http.Transport).Clone()
		t.ForceAttemptHTTP2 = true
		t.MaxIdleConns = 100
		t.MaxIdleConnsPerHost = 32
		if pc.Timeout > 0 {
			t.ResponseHeaderTimeout = pc.Timeout
			t.TLSHandshakeTimeout = 10 * time.Second
		}
		clients[name] = &http.Client{Transport: t}
	}
	return clients
}
