package server

import (
	"os"
	"path/filepath"
	"testing"
	native "ur-backupos/internal/restic"
	"ur-backupos/internal/restorebinding"
	"ur-backupos/internal/testsupport"
)

func TestPrivateServerRestoreConfiguration(t *testing.T) {
	for _, name := range []string{"default", "whole", "literal", "manual", "empty", "duplicate", "missing", "wrong-policy", "wrong-source", "trust-overlap", "root-swap", "partial", "catalog", "catalog-manual", "catalog-uncovered"} {
		t.Run(name, func(t *testing.T) {
			store := modelJobStore(t)
			base := testsupport.TempDir(t)
			dir := func(name string) string {
				p := filepath.Join(base, name)
				if err := os.Mkdir(p, 0700); err != nil {
					t.Fatal(err)
				}
				return p
			}
			file := func(name string) string {
				p := filepath.Join(base, name)
				if err := os.WriteFile(p, []byte("synthetic"), 0600); err != nil {
					t.Fatal(err)
				}
				return p
			}
			cfg := Config{CertificateFile: file("cert"), KeyFile: file("key"), ClientCAFile: file("ca")}
			c := LocalJobs{Binary: file("engine"), RuntimeDirectory: dir("runtime"), VaultIdentity: file("vault"), SourceProcess: &native.SourceProcessConfig{Binary: file("helper"), ScratchDirectory: dir("scratch")}, Bindings: []native.Binding{{PolicyID: "daily", SourceID: "source", RepositoryID: "repo", SourcePath: dir("source"), RepositoryPath: dir("repo"), SourceProfileDirectory: dir("source-profile")}}}
			root := dir("restore-parent")
			profile := filepath.Join(base, "restore-profile")
			if err := restorebinding.Initialize(profile, []restorebinding.Registration{{ID: "restore", PolicyID: "daily", SourceID: "source", RepositoryID: "repo", Root: root}}, []string{store.Directory()}); err != nil {
				t.Fatal(err)
			}
			c.Restores = &LocalRestores{Destinations: []LocalRestoreDestination{{Registry: profile, DestinationID: "restore", PolicyID: "daily"}}, Automatic: true}
			rejected := false
			switch name {
			case "default":
				c.Restores = nil
			case "literal":
				c.Restores.LiteralV2 = true
			case "catalog":
				c.Restores.Catalogs = true
			case "catalog-manual":
				c.Restores.Catalogs = true
				c.Restores.Automatic = false
			case "catalog-uncovered":
				c.Restores.Catalogs = true
				c.Bindings = append(c.Bindings, native.Binding{PolicyID: "weekly", SourceID: "other", RepositoryID: "other-repo", SourcePath: dir("other-source"), RepositoryPath: dir("other-repo"), SourceProfileDirectory: dir("other-profile")})
				rejected = true
			case "manual":
				c.Restores.Automatic = false
			case "empty":
				c.Restores.Destinations = nil
				rejected = true
			case "duplicate":
				c.Restores.Destinations = append(c.Restores.Destinations, c.Restores.Destinations[0])
				rejected = true
			case "missing":
				c.Restores.Destinations[0].Registry = filepath.Join(base, "missing")
				rejected = true
			case "wrong-policy":
				c.Restores.Destinations[0].PolicyID = "weekly"
				rejected = true
			case "wrong-source":
				c.Bindings[0].SourceID = "foreign"
				rejected = true
			case "trust-overlap":
				cfg.KeyFile = filepath.Join(root, "key")
				if err := os.WriteFile(cfg.KeyFile, []byte("synthetic"), 0600); err != nil {
					t.Fatal(err)
				}
				rejected = true
			case "root-swap":
				if err := os.Rename(root, root+"-old"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(root, 0700); err != nil {
					t.Fatal(err)
				}
				rejected = true
			case "partial":
				c.Restores.Destinations = append(c.Restores.Destinations, LocalRestoreDestination{Registry: profile, DestinationID: "unknown", PolicyID: "daily"})
				rejected = true
			}
			out := native.Config{Store: store}
			err := configureLocalRestores(cfg, c, nil, nil, &out)
			if rejected {
				if err == nil {
					t.Fatal("unsafe restore configuration accepted")
				}
				if out.CatalogJobs || out.RestoreTargets || out.RestoreJobs || out.RestoreLiteralV2 || len(out.RestoreDestinations) != 0 {
					t.Fatal("partial authority published")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if name == "default" {
				if out.RestoreTargets || out.RestoreJobs || len(out.RestoreDestinations) != 0 {
					t.Fatal("default upgraded")
				}
				return
			}
			if !out.RestoreTargets || out.RestoreJobs != c.Restores.Automatic || out.CatalogJobs != c.Restores.Catalogs || out.RestoreLiteralV2 != c.Restores.LiteralV2 || len(out.RestoreDestinations) != 1 {
				t.Fatal("explicit capabilities lost")
			}
			b := out.RestoreDestinations[0]
			if b.ID() != "restore" || b.PolicyID() != "daily" || b.Check() != nil {
				t.Fatal("private destination not bound")
			}
			c.Restores.Destinations[0].DestinationID = "mutated"
			if out.RestoreDestinations[0].ID() != "restore" {
				t.Fatal("caller mutation changed binding")
			}
			entries, err := os.ReadDir(root)
			if err != nil || len(entries) != 0 {
				t.Fatal("configuration created target")
			}
		})
	}
}
