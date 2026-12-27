package restic

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"testing"
)

// Interrupted at every point, a repeated call ends with one usable repository
// and never touches a prefix that already holds an object.
func TestCreateRepositoryResumesAfterEveryInterruption(t *testing.T) {
	stop := errors.New("interrupted")
	for name, first := range map[string]struct {
		key, config bool
		prefix      string
	}{
		"before the key":  {false, false, "r1"},
		"after the key":   {true, false, "r2"},
		"after the write": {true, true, "r1"},
	} {
		t.Run(name, func(t *testing.T) {
			keys, configs, creates := map[string]bool{}, map[string]string{}, 0
			i := repositoryInitializer{
				inspect: func(p string) ([]byte, bool, error) {
					if c, ok := configs[p]; ok {
						return []byte(c), true, nil
					}
					return nil, keys[p], nil
				},
				create: func(p string) error {
					if keys[p] {
						t.Fatal("created over existing objects")
					}
					creates++
					key, config, err := true, true, error(nil)
					if creates == 1 {
						key, config, err = first.key, first.config, stop
					}
					if key {
						keys[p] = true
					}
					if config {
						configs[p] = "config-" + p
					}
					return err
				},
				identity: func(p string) (string, error) { return "id-" + p, nil },
			}
			got, err := createRepository(i)
			if (err == nil) != first.config {
				t.Fatal("first attempt", got, err)
			}
			for range 2 {
				if got, err = createRepository(i); err != nil {
					t.Fatal(err)
				}
				sum := sha256.Sum256([]byte("config-" + first.prefix))
				if got != (CreatedRepository{first.prefix, "id-" + first.prefix, hex.EncodeToString(sum[:])}) || len(configs) != 1 {
					t.Fatal(got, configs)
				}
			}
			// A storage failure is no empty bucket.
			i.inspect = func(string) ([]byte, bool, error) { return nil, false, stop }
			i.create = func(string) error { t.Fatal("created without knowing the bucket"); return nil }
			if _, err = createRepository(i); !errors.Is(err, stop) {
				t.Fatal(err)
			}
		})
	}
}
