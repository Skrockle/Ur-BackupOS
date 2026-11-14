//go:build linux && amd64

package nativelab

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/containerexec"
)

// The native PostgreSQL PITR evidence: a source container with synthetic
// timestamped data, a physical base backup with the archived WAL chain, and
// an isolated replay to a target time with SQL verification. The tools run
// in the digest-pinned image; the credentials travel through an env file,
// never argv.
func TestNativePostgreSQLPITR(t *testing.T) {
	bin := os.Getenv("URBACKUPOS_TEST_CONTAINER_BIN")
	if bin == "" {
		bin = "podman"
	}
	if _, err := exec.LookPath(bin); err != nil {
		t.Skip("no container runtime available")
	}
	image := "docker.io/library/postgres:16-alpine"
	digest := os.Getenv("URBACKUPOS_TEST_CONTAINER_DIGEST")
	if digest == "" {
		t.Skip("no pinned container digest provided")
	}
	engine, err := containerexec.Open(bin, image, digest)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	sum := make([]byte, 8)
	if _, err = rand.Read(sum); err != nil {
		t.Fatal(err)
	}
	suffix := hex.EncodeToString(sum)
	network := "ubos-pitr-" + suffix
	baseDir := filepath.Join(root, "base")
	walDir := filepath.Join(root, "wal")
	confDir := filepath.Join(root, "conf")
	envFile := filepath.Join(root, "env")
	for _, dir := range []string{baseDir, walDir, confDir} {
		if err = os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// The isolated lab network carries synthetic data only; replication
	// authenticates with the lab password through the env file.
	hba := "local all all trust\nhost all all all scram-sha-256\nhost replication postgres all scram-sha-256\n"
	// 0644: no secret material, and the rootless container maps the server
	// process to an unprivileged uid that must read the file.
	if err = os.WriteFile(filepath.Join(confDir, "pg_hba.conf"), []byte(hba), 0o644); err != nil {
		t.Fatal(err)
	}
	password := "ubos-lab-" + suffix
	if err = os.WriteFile(envFile, []byte("POSTGRES_PASSWORD="+password+"\nPGPASSWORD="+password+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	orchestrate := func(args ...string) string {
		out, err := exec.Command(bin, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("orchestration %v: %s", err, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	t.Cleanup(func() {
		_ = exec.Command(bin, "rm", "-f", "ubos-pitr-src-"+suffix).Run()
		_ = exec.Command(bin, "rm", "-f", "ubos-pitr-replay-"+suffix).Run()
		_ = exec.Command(bin, "network", "rm", network).Run()
	})

	// The isolated lab network and the source server with WAL archiving.
	orchestrate("network", "create", network)
	src := containerexec.Options{EnvFile: envFile, Network: network, Userns: "keep-id:uid=70,gid=70", Detached: true, Name: "ubos-pitr-src-" + suffix}
	archiveCmd := "test ! -f /wal-archive/%f && cp %p /wal-archive/%f"
	if _, err = engine.Run(context.Background(), 2*time.Minute, containerexec.Options{EnvFile: envFile, Network: network, Userns: "keep-id:uid=70,gid=70", Volumes: []string{confDir + ":/conf:ro,Z", walDir + ":/wal-archive:Z"}, Detached: true, Name: src.Name}, "postgres", "-c", "hba_file=/conf/pg_hba.conf", "-c", "archive_mode=on", "-c", "archive_command="+archiveCmd, "-c", "wal_level=replica"); err != nil {
		t.Fatal("source container failed", err)
	}
	ctx := context.Background()
	ready := false
	for i := 0; i < 120 && !ready; i++ {
		if _, err := engine.Run(ctx, 30*time.Second, containerexec.Options{EnvFile: envFile, Network: network, Userns: "keep-id:uid=70,gid=70"}, "pg_isready", "-h", src.Name, "-U", "postgres"); err == nil {
			ready = true
		}
		time.Sleep(500 * time.Millisecond)
	}
	if !ready {
		t.Fatal("source server did not become ready")
	}
	sql := func(statements ...string) {
		tool := containerexec.Options{EnvFile: envFile, Network: network, Userns: "keep-id:uid=70,gid=70"}
		result, err := engine.Run(ctx, time.Minute, tool, "psql", "-h", src.Name, "-U", "postgres", "-v", "ON_ERROR_STOP=1", "-c", strings.Join(statements, "; "))
		if err != nil {
			t.Fatal("SQL failed", err, string(result.Stderr))
		}
	}
	// Synthetic timestamped data: t0 rows before the base backup, t1 rows
	// after it, and a t2 marker that must NOT survive the point-in-time
	// replay.
	sql("CREATE TABLE pitr_probe (id serial primary key, marker text, stamped timestamptz default now())",
		"INSERT INTO pitr_probe (marker) VALUES ('t0-before-base')")
	time.Sleep(1100 * time.Millisecond)
	// The physical base backup through the pinned toolset.
	result, err := engine.Run(ctx, 5*time.Minute, containerexec.Options{EnvFile: envFile, Network: network, Userns: "keep-id:uid=70,gid=70", Volumes: []string{baseDir + ":/base:Z"}}, "pg_basebackup", "-h", src.Name, "-U", "postgres", "-D", "/base", "--format=plain", "--wal-method=stream")
	if err != nil {
		t.Fatal("base backup failed", err, string(result.Stderr))
	}
	time.Sleep(1100 * time.Millisecond)
	sql("INSERT INTO pitr_probe (marker) VALUES ('t1-after-base')")
	time.Sleep(1100 * time.Millisecond)
	// The target time is now, strictly before the t2 insert that follows.
	t2Time := time.Now().UTC()
	sql("INSERT INTO pitr_probe (marker) VALUES ('t2-must-not-survive')")
	// The WAL chain: two forced segment switches so the archived WAL covers
	// everything up to the target time.
	for i := 0; i < 2; i++ {
		if _, err = engine.Run(ctx, time.Minute, containerexec.Options{EnvFile: envFile, Network: network, Userns: "keep-id:uid=70,gid=70"}, "psql", "-h", src.Name, "-U", "postgres", "-c", "SELECT pg_switch_wal()"); err != nil {
			t.Fatal("WAL switch failed")
		}
		time.Sleep(1500 * time.Millisecond)
	}

	// The isolated replay: the base with the archived WAL chain to a target
	// time between t1 and t2.
	target := filepath.Join(root, "replay")
	if err = exec.Command("cp", "-a", baseDir, target).Run(); err != nil {
		t.Fatal(err)
	}
	// PostgreSQL expects the space-separated timestamp with the offset, not
	// the RFC3339 form.
	conf := "restore_command = 'cp /wal-archive/%f %p'\nrecovery_target_time = '" + t2Time.Format("2006-01-02 15:04:05.999999999-07") + "'\nrecovery_target_action = 'promote'\n"
	if err = os.WriteFile(filepath.Join(target, "postgresql.auto.conf"), []byte(conf), 0o600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(target, "recovery.signal"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	replay := containerexec.Options{EnvFile: envFile, Network: network, Userns: "keep-id:uid=70,gid=70", Detached: true, Name: "ubos-pitr-replay-" + suffix, Volumes: []string{target + ":/var/lib/postgresql/data:Z", walDir + ":/wal-archive:Z"}}
	if _, err = engine.Run(ctx, 2*time.Minute, replay, "postgres"); err != nil {
		t.Fatal("replay container failed", err)
	}
	ready = false
	for i := 0; i < 180 && !ready; i++ {
		if _, err := engine.Run(ctx, 30*time.Second, containerexec.Options{EnvFile: envFile, Network: network, Userns: "keep-id:uid=70,gid=70"}, "pg_isready", "-h", replay.Name, "-U", "postgres"); err == nil {
			ready = true
		}
		time.Sleep(500 * time.Millisecond)
	}
	if !ready {
		t.Fatal("replay server did not become ready")
	}
	// The SQL verification: t0 and t1 survive, t2 does not.
	probe := containerexec.Options{EnvFile: envFile, Network: network, Userns: "keep-id:uid=70,gid=70"}
	result, err = engine.Run(ctx, time.Minute, probe, "psql", "-h", replay.Name, "-U", "postgres", "-t", "-c", "SELECT marker FROM pitr_probe ORDER BY id")
	if err != nil {
		t.Fatal("replay probe failed", err, string(result.Stderr))
	}
	out := string(result.Stdout)
	for _, want := range []string{"t0-before-base", "t1-after-base"} {
		if !strings.Contains(out, want) {
			t.Fatal("replay lost expected row", want, out)
		}
	}
	if strings.Contains(out, "t2-must-not-survive") {
		t.Fatal("replay crossed the recovery target time", out)
	}
	fmt.Fprintln(os.Stderr, "PostgreSQL PITR evidence: base backup, WAL chain and point-in-time replay verified")
}
