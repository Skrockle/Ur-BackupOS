package restic

import (
	"encoding/json"
	"errors"
	"path/filepath"

	"ur-backupos/internal/nativeexec"
	"ur-backupos/internal/privatefs"
)

var errForeignEngine = errors.New("native runtime belongs to an engine this release does not know")

// engines and readable are variables only for tests.
var (
	engines  = nativeexec.Restics()
	readable = nativeexec.ReadableRestics()
)

func readableVersion(program string) bool {
	for _, v := range readable {
		if program == "restic "+v {
			return true
		}
	}
	return false
}

// RuntimeEngine returns the digest of the engine an existing runtime was
// created with. Any engine outside the list of this release is refused.
func RuntimeEngine(directory string) (string, error) {
	pin, err := runtimeEngine(directory)
	return pin.Digest, err
}

func runtimeEngine(directory string) (nativeexec.Restic, error) {
	bundle, err := privatefs.ReadBundle(filepath.Join(directory, "config"), runtimeKind, []string{runtimeFile})
	if err != nil {
		return nativeexec.Restic{}, err
	}
	// Only the choice is made here; openRuntime compares the whole record.
	var stored struct {
		Version string `json:"engine_version"`
		Digest  string `json:"engine_digest"`
	}
	if json.Unmarshal(bundle[runtimeFile], &stored) != nil {
		return nativeexec.Restic{}, ErrUnavailable
	}
	for _, e := range engines {
		if e.Version == stored.Version && e.Digest == stored.Digest {
			return e, nil
		}
	}
	return nativeexec.Restic{}, errForeignEngine
}
