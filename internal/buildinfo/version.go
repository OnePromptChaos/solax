package buildinfo

import "runtime/debug"

// Version can be overridden at link time with
// -ldflags "-X github.com/austiecodes/solax/internal/buildinfo.Version=vX.Y.Z".
var Version = "dev"

// Effective returns the configured build version, falling back to module build
// info when available, or "dev".
func Effective() string {
	if Version != "" && Version != "dev" {
		return Version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return "dev"
}
