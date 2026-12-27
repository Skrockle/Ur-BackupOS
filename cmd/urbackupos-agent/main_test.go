package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ur-backupos/internal/testsupport"
)

func configContent(root string) string {
	path := func(name string) string { return strings.ReplaceAll(filepath.Join(root, name), "\\", "\\\\") }
	return `{
  "controller_url": "https://controller.invalid",
  "server_ca_file": "` + path("server-ca.pem") + `",
  "client_ca_file": "` + path("client-ca.pem") + `",
  "request_directory": "` + path("request") + `",
  "identity_file": "` + path("identity.txt") + `",
  "certificate_file": "` + path("certificate.pem") + `",
  "grant_identity_file": "` + path("grant-identity.txt") + `",
  "grant_file": "` + path("grant.age") + `",
  "agent_id": "agent",
  "instance": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
  "binding": {"source_id": "source", "repository_id": "repo", "policy_ids": ["daily"]},
  "native_repository_id": "` + strings.Repeat("7", 64) + `",
  "native_config_sha256": "` + strings.Repeat("8", 64) + `",
  "maximum_millis": 60000,
  "watch_millis": 30000,
  "poll_millis": 5000,
  "launcher": {
    "launcher_path": "` + path("urbackupos-source-exec") + `",
    "launcher_sha256": "` + strings.Repeat("9", 64) + `",
    "engine_path": "` + path("restic") + `",
    "profile_dir": "` + path("profile") + `",
    "protected": ["` + path("restic") + `", "` + path("profile") + `"],
    "repository_path": "` + path("repository") + `",
    "runtime_dir": "` + path("runtime") + `"
  }
}`
}

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(testsupport.TempDir(t), "agent.json")
	if e := os.WriteFile(path, []byte(content), 0o600); e != nil {
		t.Fatal(e)
	}
	return path
}

func TestAgentConfigAcceptsCompleteProtectedConfiguration(t *testing.T) {
	root := testsupport.TempDir(t)
	cfg, e := readAgentConfig(writeConfig(t, configContent(root)))
	if e != nil {
		t.Fatal(e)
	}
	if cfg.AgentID != "agent" || cfg.Instance != strings.Repeat("a", 32) || len(cfg.Binding.PolicyIDs) != 1 || cfg.PollMillis != 5000 {
		t.Fatal("complete protected configuration not parsed", cfg)
	}
	// Without a pre-placed envelope the agent requests it from the controller.
	controller := strings.Replace(configContent(root), `  "grant_file": "`+strings.ReplaceAll(filepath.Join(root, "grant.age"), "\\", "\\\\")+`",
`, "", 1)
	if cfg, e := readAgentConfig(writeConfig(t, controller)); e != nil || cfg.GrantFile != "" {
		t.Fatal("controller grant delivery configuration rejected", e)
	}
	if _, e := readAgentConfig(filepath.Join("relative", "agent.json")); e == nil {
		t.Fatal("relative configuration path accepted")
	}
}

func TestAgentConfigManifestOptInIsExplicit(t *testing.T) {
	root := testsupport.TempDir(t)
	cfg, e := readAgentConfig(writeConfig(t, configContent(root)))
	if e != nil || cfg.Manifest {
		t.Fatal("manifest mode on without explicit opt-in", e)
	}
	enabled := strings.Replace(configContent(root), `"poll_millis": 5000,`, `"poll_millis": 5000,
  "manifest": true,`, 1)
	if cfg, e := readAgentConfig(writeConfig(t, enabled)); e != nil || !cfg.Manifest {
		t.Fatal("explicit manifest opt-in not parsed", e)
	}
	invalid := strings.Replace(configContent(root), `"poll_millis": 5000,`, `"poll_millis": 5000,
  "manifest": "yes",`, 1)
	if _, e := readAgentConfig(writeConfig(t, invalid)); e == nil {
		t.Fatal("non-boolean manifest opt-in accepted")
	}
}

func TestAgentConfigRejectsUnsafeValues(t *testing.T) {
	root := testsupport.TempDir(t)
	base := configContent(root)
	named := func(name string) string { return strings.ReplaceAll(filepath.Join(root, name), "\\", "\\\\") }
	for name, change := range map[string]func() string{
		"controller-scheme": func() string {
			return strings.Replace(base, "https://controller.invalid", "http://controller.invalid", 1)
		},
		"controller-user": func() string {
			return strings.Replace(base, "https://controller.invalid", "https://user:password@controller.invalid", 1)
		},
		"relative-file": func() string { return strings.Replace(base, named("identity.txt"), "identity.txt", 1) },
		"directory-path": func() string {
			return strings.Replace(base, named("identity.txt"), filepath.ToSlash(root)+"/../"+filepath.Base(root)+"/identity.txt", 1)
		},
		"repository-digest":   func() string { return strings.Replace(base, strings.Repeat("7", 64), strings.Repeat("7", 63), 1) },
		"config-digest-shape": func() string { return strings.Replace(base, strings.Repeat("8", 64), strings.Repeat("g", 64), 1) },
		"launcher-digest":     func() string { return strings.Replace(base, strings.Repeat("9", 64), strings.Repeat("9", 32), 1) },
		"instance":            func() string { return strings.Replace(base, strings.Repeat("a", 32), "short", 1) },
		"maximum-low":         func() string { return strings.Replace(base, `"maximum_millis": 60000`, `"maximum_millis": 0`, 1) },
		"maximum-high": func() string {
			return strings.Replace(base, `"maximum_millis": 60000`, `"maximum_millis": 604800001`, 1)
		},
		"watch-high":         func() string { return strings.Replace(base, `"watch_millis": 30000`, `"watch_millis": 604800001`, 1) },
		"poll-low":           func() string { return strings.Replace(base, `"poll_millis": 5000`, `"poll_millis": 100`, 1) },
		"poll-high":          func() string { return strings.Replace(base, `"poll_millis": 5000`, `"poll_millis": 3600001`, 1) },
		"binding-empty":      func() string { return strings.Replace(base, `"policy_ids": ["daily"]`, `"policy_ids": []`, 1) },
		"protected-empty":    func() string { return strings.Replace(base, `"`+named("restic")+`", "`+named("profile")+`"`, "", 1) },
		"protected-relative": func() string { return strings.Replace(base, named("profile"), "profile", 1) },
		"control-character": func() string {
			return strings.Replace(base, named("identity.txt"), filepath.ToSlash(filepath.Join(root, "id\tentity.txt")), 1)
		},
		"unknown-field": func() string {
			return strings.Replace(base, `"agent_id": "agent",`, `"agent_id": "agent", "command": "untrusted",`, 1)
		},
		"duplicate-field": func() string {
			return strings.Replace(base, `"agent_id": "agent",`, `"agent_id": "agent", "agent_id": "agent",`, 1)
		},
		"missing-launcher": func() string {
			return strings.Replace(base, `"launcher_path": "`+named("urbackupos-source-exec")+`"`, `"launcher_path": ""`, 1)
		},
	} {
		if _, e := readAgentConfig(writeConfig(t, change())); e == nil {
			t.Fatal("unsafe agent configuration accepted", name)
		}
	}
}

func TestAgentConfigTakesOneAddressOrAListOfTheSameController(t *testing.T) {
	root := testsupport.TempDir(t)
	single := `"controller_url": "https://controller.invalid"`
	list := strings.Replace(configContent(root), single, `"controller_urls": ["https://192.168.1.20:9300", "https://10.0.0.5:9300"]`, 1)
	if cfg, e := readAgentConfig(writeConfig(t, list)); e != nil || cfg.ControllerURL != "" || len(cfg.ControllerURLs) != 2 {
		t.Fatal("address list refused", e)
	}
	for _, bad := range []string{
		single + `, "controller_urls": ["https://10.0.0.5:9300"]`,
		`"controller_urls": []`,
		`"controller_urls": ["https://192.168.1.20:9300", "http://10.0.0.5:9300"]`,
	} {
		if _, e := readAgentConfig(writeConfig(t, strings.Replace(configContent(root), single, bad, 1))); e == nil {
			t.Fatal("accepted", bad)
		}
	}
}
