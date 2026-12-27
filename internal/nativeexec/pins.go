package nativeexec

// Restic's qualified profile is shared without importing the controller/Vault
// adapter into small launcher processes. See deploy/backends for provenance.
const ResticVersion = "0.20.0"
const ResticLinuxAMD64Digest = "4cc7de55042603191bdbd102ed4046f50d1aa28d284c76e49fd460d4ebb07c94"

// Restic is one qualified engine build.
type Restic struct{ Version, Digest string }

// Restics lists the engines a stored runtime may name: the current one first,
// then the one of the release before. A runtime keeps the engine it was created
// with (docs/architecture/2026-12-27-engine-succession.md). A launcher runs only
// the engine it was built with.
func Restics() []Restic {
	return []Restic{
		{ResticVersion, ResticLinuxAMD64Digest},
		{"0.19.1", "0196ad084c189da99b47cc6dfab3a738d5196949864034851faa86d0b233800e"},
	}
}

// ReadableRestics lists the versions whose backups this release reads. An entry
// is never removed: backups outlive the engine that wrote them.
func ReadableRestics() []string { return []string{ResticVersion, "0.19.1"} }
