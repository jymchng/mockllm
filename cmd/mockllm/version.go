package main

import "runtime/debug"

// version is set by release and Docker builds: -ldflags "-X main.version=v1.2.3".
var version string

// Version is the running MockLLM version. It always comes from the git tag:
// never write a version number in the source.
var Version = resolveVersion(version, debug.ReadBuildInfo)

// resolveVersion prefers the linker-provided version, then the module version
// Go records for `go install ...@v1.2.3` and for builds in a git checkout.
func resolveVersion(linked string, buildInfo func() (*debug.BuildInfo, bool)) string {
	if linked != "" {
		return linked
	}
	if info, ok := buildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return "dev"
}
