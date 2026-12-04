package backuptags

import (
	"strings"
	"testing"
)

func TestManifestAttributionIsDistinctFromDataAttribution(t *testing.T) {
	instance, execution := strings.Repeat("9", 32), strings.Repeat("a", 32)
	data, err := New(instance, "daily", "job", execution)
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := NewManifest(instance, "daily", "job", execution)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, _, err := Parse(manifest); err == nil {
		t.Fatal("manifest attribution parsed as a data point")
	}
	if _, _, _, _, err := ParseManifest(data); err == nil {
		t.Fatal("data attribution parsed as a manifest point")
	}
	i, p, j, e, err := ParseManifest(manifest)
	if err != nil || i != instance || p != "daily" || j != "job" || e != execution {
		t.Fatal("manifest attribution lost its identity", err)
	}
	for name, tags := range map[string][]string{
		"duplicate-role": append(append([]string{}, data...), ManifestRole, ManifestRole),
		"foreign-role":   append(append([]string{}, data...), "ubos-role:other"),
		"role-only":      {ManifestRole},
		"missing-tag":    {data[0], data[1], data[2], ManifestRole, ManifestRole},
	} {
		if _, _, _, _, err := ParseManifest(tags); err == nil {
			t.Fatal(name, "accepted")
		}
	}
	if _, err := NewManifest("bad", "daily", "job", execution); err == nil {
		t.Fatal("manifest attribution accepted a malformed instance")
	}
}
