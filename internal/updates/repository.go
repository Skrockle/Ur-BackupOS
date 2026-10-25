// Package updates implements the shared, opt-in native development update path.
// TUF supplies the cryptographic metadata protocol; this package supplies the
// product's fixed component/platform contract and local installation policy.
package updates

import (
	"crypto"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"

	"ur-backupos/internal/strictjson"

	"github.com/sigstore/sigstore/pkg/signature"
	"github.com/theupdateframework/go-tuf/v2/metadata"
)

const MaxBinaryBytes int64 = 128 << 20

var revisionPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)

// Components returns a copy, preventing callers from changing the release set.
func Components() []string { return []string{"urbackupos-check", "urbackupos-update"} }

func Platforms() []string {
	return []string{"linux-amd64", "linux-arm64", "darwin-amd64", "darwin-arm64", "windows-amd64"}
}

func TargetName(component, platform string) (string, error) {
	validComponent, validPlatform := false, false
	for _, candidate := range Components() {
		validComponent = validComponent || component == candidate
	}
	for _, candidate := range Platforms() {
		validPlatform = validPlatform || platform == candidate
	}
	if !validComponent || !validPlatform {
		return "", errors.New("unsupported update component or platform")
	}
	name := component + "-" + platform
	if platform == "windows-amd64" {
		name += ".exe"
	}
	return name, nil
}

type Identity struct {
	Schema  int    `json:"schema"`
	Channel string `json:"channel"`
	Commit  string `json:"commit"`
	Version int64  `json:"version"`
}

func (i Identity) valid() bool {
	return i.Schema == 1 && i.Channel == "development" && revisionPattern.MatchString(i.Commit) && i.Version > 0
}

// Trust separates the offline root from the three online publishing keys.
// Private fields are returned only to the explicit offline initialization tool.
type Trust struct{ Root, RootKey, OnlineKeys []byte }

type onlineKeys struct {
	Targets   []byte `json:"targets"`
	Snapshot  []byte `json:"snapshot"`
	Timestamp []byte `json:"timestamp"`
}

func Initialize(now time.Time) (Trust, error) {
	root := metadata.Root(now.UTC().Add(365 * 24 * time.Hour))
	keys := map[string]ed25519.PrivateKey{}
	for _, role := range []string{"root", "targets", "snapshot", "timestamp"} {
		_, key, err := ed25519.GenerateKey(nil)
		if err != nil {
			return Trust{}, errors.New("generate update key")
		}
		keys[role] = key
		public, err := metadata.KeyFromPublicKey(key.Public())
		if err != nil {
			return Trust{}, err
		}
		if err = root.Signed.AddKey(public, role); err != nil {
			return Trust{}, err
		}
	}
	signer, err := signature.LoadSigner(keys["root"], crypto.Hash(0))
	if err != nil {
		return Trust{}, err
	}
	if _, err = root.Sign(signer); err != nil {
		return Trust{}, err
	}
	rootBytes, err := root.ToBytes(false)
	if err != nil {
		return Trust{}, err
	}
	online, err := json.Marshal(onlineKeys{keys["targets"], keys["snapshot"], keys["timestamp"]})
	if err != nil {
		return Trust{}, err
	}
	return Trust{Root: rootBytes, RootKey: append([]byte(nil), keys["root"]...), OnlineKeys: online}, nil
}

// BuildFeed creates an immutable TUF repository containing exactly one complete
// build of every supported platform. No file is executed or installed here.
func BuildFeed(rootBytes, keyBytes []byte, version int64, commit string, files map[string][]byte, now time.Time) (map[string][]byte, error) {
	identity := Identity{1, "development", commit, version}
	if !identity.valid() || len(files) != len(Platforms())*len(Components()) {
		return nil, errors.New("invalid development release")
	}
	root, err := metadata.Root().FromBytes(rootBytes)
	if err != nil {
		return nil, errors.New("invalid trusted root")
	}
	if err = root.VerifyDelegate("root", root); err != nil || !root.Signed.Expires.After(now) {
		return nil, errors.New("untrusted or expired root")
	}
	var keys onlineKeys
	if len(keyBytes) > 4096 || strictjson.Decode(keyBytes, &keys) != nil {
		return nil, errors.New("invalid online keys")
	}
	targets := metadata.Targets(now.UTC().Add(7 * 24 * time.Hour))
	targets.Signed.Version = version
	custom, err := json.Marshal(identity)
	if err != nil {
		return nil, err
	}
	feed := map[string][]byte{"1.root.json": append([]byte(nil), rootBytes...)}
	var total int64
	for _, platform := range Platforms() {
		for _, component := range Components() {
			name, _ := TargetName(component, platform)
			data, ok := files[name]
			total += int64(len(data))
			if !ok || len(data) == 0 || int64(len(data)) > MaxBinaryBytes || total > 512<<20 {
				return nil, errors.New("incomplete or oversized release")
			}
			target, err := metadata.TargetFile().FromBytes(name, data, "sha256")
			if err != nil {
				return nil, err
			}
			raw := json.RawMessage(custom)
			target.Custom = &raw
			targets.Signed.Targets[name] = target
			feed[hex.EncodeToString(target.Hashes["sha256"])+"."+name] = append([]byte(nil), data...)
		}
	}
	targetData, err := signRole(root, "targets", keys.Targets, targets)
	if err != nil {
		return nil, err
	}
	feed[fmt.Sprintf("%d.targets.json", version)] = targetData
	snapshot := metadata.Snapshot(now.UTC().Add(7 * 24 * time.Hour))
	snapshot.Signed.Version = version
	snapshot.Signed.Meta["targets.json"] = metadata.MetaFile(version)
	snapshot.Signed.Meta["targets.json"].Length = int64(len(targetData))
	snapshotData, err := signRole(root, "snapshot", keys.Snapshot, snapshot)
	if err != nil {
		return nil, err
	}
	feed[fmt.Sprintf("%d.snapshot.json", version)] = snapshotData
	timestamp := metadata.Timestamp(now.UTC().Add(48 * time.Hour))
	timestamp.Signed.Version = version
	timestamp.Signed.Meta["snapshot.json"] = metadata.MetaFile(version)
	timestamp.Signed.Meta["snapshot.json"].Length = int64(len(snapshotData))
	timestampData, err := signRole(root, "timestamp", keys.Timestamp, timestamp)
	if err != nil {
		return nil, err
	}
	feed["timestamp.json"] = timestampData
	return feed, nil
}

func signRole[T metadata.Roles](root *metadata.Metadata[metadata.RootType], role string, key []byte, value *metadata.Metadata[T]) ([]byte, error) {
	if len(key) != ed25519.PrivateKeySize {
		return nil, errors.New("invalid online key")
	}
	signer, err := signature.LoadSigner(ed25519.PrivateKey(key), crypto.Hash(0))
	if err != nil {
		return nil, errors.New("invalid online signer")
	}
	if _, err = value.Sign(signer); err != nil {
		return nil, errors.New("sign update metadata")
	}
	if err = root.VerifyDelegate(role, value); err != nil {
		return nil, errors.New("online signer does not match trusted root")
	}
	return value.ToBytes(false)
}
