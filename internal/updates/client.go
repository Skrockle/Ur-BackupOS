package updates

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"ur-backupos/internal/strictjson"

	"github.com/theupdateframework/go-tuf/v2/metadata"
	"github.com/theupdateframework/go-tuf/v2/metadata/config"
	"github.com/theupdateframework/go-tuf/v2/metadata/fetcher"
	"github.com/theupdateframework/go-tuf/v2/metadata/updater"
)

const feedBase = "https://updates.invalid/"

type Program struct {
	Data   []byte
	SHA256 string
}
type Prepared struct {
	Identity Identity
	Programs map[string]Program
}

// Prepare verifies a complete development program set. The caller must hold the
// installation lock and own the private cache directory. It never executes code.
func Prepare(cache string, bootstrap []byte, platform string, source fetcher.Fetcher) (Prepared, error) {
	if _, err := TargetName("urbackupos-update", platform); err != nil {
		return Prepared{}, err
	}
	if source == nil || len(bootstrap) == 0 || len(bootstrap) > 64<<10 {
		return Prepared{}, errors.New("invalid update trust configuration")
	}
	if err := privateDir(cache); err != nil {
		return Prepared{}, err
	}
	anchor := sha256.Sum256(bootstrap)
	anchorBytes := []byte(hex.EncodeToString(anchor[:]))
	anchorPath := filepath.Join(cache, "bootstrap.sha256")
	if prior, err := ReadLocal(anchorPath, 64, false); err == nil {
		if !bytes.Equal(prior, anchorBytes) {
			return Prepared{}, errors.New("update bootstrap differs from initialized trust")
		}
	} else if _, statErr := os.Lstat(anchorPath); !os.IsNotExist(statErr) {
		return Prepared{}, errors.New("invalid local trust anchor")
	} else {
		for _, name := range []string{"root.json", "timestamp.json", "snapshot.json", "targets.json"} {
			if _, err := os.Lstat(filepath.Join(cache, name)); !os.IsNotExist(err) {
				return Prepared{}, errors.New("existing cache without bootstrap identity")
			}
		}
		if err := writeExclusive(anchorPath, anchorBytes, 0600); err != nil {
			return Prepared{}, err
		}
	}
	trusted := bootstrap
	if _, err := os.Lstat(filepath.Join(cache, "root.json")); err == nil {
		var readErr error
		trusted, readErr = ReadLocal(filepath.Join(cache, "root.json"), 64<<10, false)
		if readErr != nil {
			return Prepared{}, errors.New("invalid cached root")
		}
	} else if !os.IsNotExist(err) {
		return Prepared{}, errors.New("read cached root")
	}
	root, err := metadata.Root().FromBytes(trusted)
	if err != nil {
		return Prepared{}, errors.New("invalid update root")
	}
	if root.VerifyDelegate("root", root) != nil {
		return Prepared{}, errors.New("invalid root signature")
	}
	var floor int64
	if _, err := os.Lstat(filepath.Join(cache, "timestamp.json")); err == nil {
		data, err := ReadLocal(filepath.Join(cache, "timestamp.json"), 16<<10, false)
		if err != nil {
			return Prepared{}, err
		}
		previous, err := metadata.Timestamp().FromBytes(data)
		if err != nil || root.VerifyDelegate("timestamp", previous) != nil {
			return Prepared{}, errors.New("invalid cached timestamp; reconcile local trust")
		}
		floor = previous.Signed.Version
	} else if !os.IsNotExist(err) {
		return Prepared{}, errors.New("read cached timestamp")
	}
	for _, name := range []string{"snapshot.json", "targets.json"} {
		if _, err := os.Lstat(filepath.Join(cache, name)); err == nil {
			if _, err = ReadLocal(filepath.Join(cache, name), 256<<10, false); err != nil {
				return Prepared{}, err
			}
		} else if !os.IsNotExist(err) {
			return Prepared{}, errors.New("read cached metadata")
		}
	}
	cfg, err := config.New(feedBase, trusted)
	if err != nil {
		return Prepared{}, err
	}
	cfg.LocalMetadataDir = cache
	cfg.LocalTargetsDir = filepath.Join(cache, "downloads")
	if err := privateDir(cfg.LocalTargetsDir); err != nil {
		return Prepared{}, err
	}
	cfg.RemoteTargetsURL = feedBase
	cfg.Fetcher = boundedFeed{source}
	cfg.MaxRootRotations = 8
	cfg.MaxDelegations = 0
	cfg.RootMaxLength = 64 << 10
	cfg.TimestampMaxLength = 16 << 10
	cfg.SnapshotMaxLength = 64 << 10
	cfg.TargetsMaxLength = 256 << 10
	up, err := updater.New(cfg)
	if err != nil {
		return Prepared{}, errors.New("initialize TUF verifier")
	}
	if err = up.Refresh(); err != nil {
		return Prepared{}, errors.New("TUF metadata verification failed")
	}
	timestampBytes, err := ReadLocal(filepath.Join(cache, "timestamp.json"), 16<<10, false)
	if err != nil {
		return Prepared{}, err
	}
	timestamp, err := metadata.Timestamp().FromBytes(timestampBytes)
	if err != nil || timestamp.Signed.Version < floor {
		return Prepared{}, errors.New("update version moved backwards")
	}
	if named, ok := source.(interface{ expectedVersion() int64 }); ok && named.expectedVersion() != timestamp.Signed.Version {
		return Prepared{}, errors.New("GitHub release name differs from signed metadata version")
	}
	result := Prepared{Programs: map[string]Program{}}
	for _, component := range Components() {
		name, _ := TargetName(component, platform)
		target, err := up.GetTargetInfo(name)
		if err != nil {
			return Prepared{}, errors.New("release lacks required platform component")
		}
		var identity Identity
		if target.Custom == nil || strictjson.Decode(*target.Custom, &identity) != nil || !identity.valid() || identity.Version != timestamp.Signed.Version {
			return Prepared{}, errors.New("invalid shared release identity")
		}
		if len(result.Programs) > 0 && result.Identity != identity {
			return Prepared{}, errors.New("mixed program builds")
		}
		result.Identity = identity
		if target.Length < 1 || target.Length > MaxBinaryBytes || len(target.Hashes) != 1 || len(target.Hashes["sha256"]) != 32 {
			return Prepared{}, errors.New("invalid program size or digest")
		}
		// Fetch verified bytes without allowing TUF to install its 0644 cache as
		// an executable. Installation remains the separate product policy below.
		digest := hex.EncodeToString(target.Hashes["sha256"])
		data, err := cfg.Fetcher.DownloadFile(feedBase+digest+"."+name, target.Length, 0)
		if err != nil || target.VerifyLengthHashes(data) != nil {
			return Prepared{}, errors.New("program integrity verification failed")
		}
		result.Programs[component] = Program{Data: data, SHA256: digest}
	}
	// TUF's atomic cache renames are additionally flushed for this native path.
	if runtime.GOOS == "linux" || runtime.GOOS == "darwin" {
		for _, name := range []string{"bootstrap.sha256", "root.json", "timestamp.json", "snapshot.json", "targets.json"} {
			f, err := openLocal(filepath.Join(cache, name))
			if err != nil {
				return Prepared{}, err
			}
			err = f.Sync()
			closeErr := f.Close()
			if errors.Join(err, closeErr) != nil {
				return Prepared{}, errors.New("flush trusted update state")
			}
		}
		if err := syncDir(cache); err != nil {
			return Prepared{}, err
		}
	}
	return result, nil
}

type boundedFeed struct{ source fetcher.Fetcher }

func (b boundedFeed) DownloadFile(raw string, max int64, _ time.Duration) ([]byte, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host != "updates.invalid" || u.RawQuery != "" || u.Fragment != "" || strings.Count(u.Path, "/") != 1 {
		return nil, errors.New("invalid feed request")
	}
	limit := int64(256 << 10)
	name := strings.TrimPrefix(u.Path, "/")
	if strings.Contains(name, ".urbackupos-") {
		limit = MaxBinaryBytes
	}
	if max < 1 || max > limit {
		return nil, errors.New("update download exceeds policy")
	}
	data, err := b.source.DownloadFile(raw, max, 0)
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > max {
		return nil, errors.New("update response exceeds limit")
	}
	return data, nil
}

func privateDir(path string) error {
	if err := os.MkdirAll(path, 0700); err != nil {
		return errors.New("create private update directory")
	}
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || (runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0) {
		return errors.New("update directory must be private and not a symlink")
	}
	return nil
}

func writeExclusive(path string, data []byte, mode os.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return errors.New("create new update file")
	}
	_, writeErr := f.Write(data)
	syncErr := f.Sync()
	closeErr := f.Close()
	if errors.Join(writeErr, syncErr, closeErr) != nil {
		return errors.New("persist new update file")
	}
	return nil
}

func syncDir(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return errors.New("open update directory for flush")
	}
	err = dir.Sync()
	closeErr := dir.Close()
	if errors.Join(err, closeErr) != nil {
		return errors.New("flush update directory")
	}
	return nil
}
