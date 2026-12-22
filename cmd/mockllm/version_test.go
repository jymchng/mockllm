package main

import (
	"runtime/debug"
	"testing"
)

func TestResolveVersion(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, linked, module string
		hasInfo              bool
		want                 string
	}{
		{"linker value wins", "v1.2.3", "v0.9.0", true, "v1.2.3"},
		{"go install uses the module version", "", "v0.1.0", true, "v0.1.0"},
		{"unstamped build", "", "(devel)", true, "dev"},
		{"empty module version", "", "", true, "dev"},
		{"no build info", "", "", false, "dev"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := resolveVersion(tt.linked, func() (*debug.BuildInfo, bool) {
				return &debug.BuildInfo{Main: debug.Module{Version: tt.module}}, tt.hasInfo
			})
			if got != tt.want {
				t.Fatalf("resolveVersion() = %q, want %q", got, tt.want)
			}
		})
	}
}
