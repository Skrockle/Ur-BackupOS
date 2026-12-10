package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/pem"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"ur-backupos/internal/state"
)

func TestOfflinePKICommands(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("native private file protection unqualified")
	}
	root := t.TempDir()
	auditDir := filepath.Join(root, "issuer-state")
	st, e := state.Initialize(context.Background(), auditDir)
	if e != nil {
		t.Fatal(e)
	}
	st.Close()
	keys, ca, request, issued := filepath.Join(root, "keys"), filepath.Join(root, "ca"), filepath.Join(root, "request"), filepath.Join(root, "issued")
	commands := [][]string{
		{"secret-key-init", "--out", keys},
		{"pki-ca-init", "--audit-dir", auditDir, "--recipient", filepath.Join(keys, "recipient.txt"), "--out", ca},
		{"pki-request", "--recipient", filepath.Join(keys, "recipient.txt"), "--out", request},
		{"pki-issue", "--audit-dir", auditDir, "--authority", ca, "--identity", filepath.Join(keys, "identity.txt"), "--request", filepath.Join(request, "request.pem"), "--out", issued},
	}
	var output bytes.Buffer
	for _, args := range commands {
		if err := run(context.Background(), args, &output); err != nil {
			t.Fatal(args[0], err)
		}
	}
	if strings.Count(output.String(), `"created":true`) != 4 {
		t.Fatal("missing completion")
	}
	st, e = state.Open(context.Background(), auditDir)
	if e != nil {
		t.Fatal(e)
	}
	events, e := st.VaultAudit(context.Background(), state.LocalVaultCaller())
	st.Close()
	if e != nil || len(events) != 4 {
		t.Fatal("issuer audit incomplete", e)
	}
	for i, certificatePath := range []string{filepath.Join(ca, "ca.pem"), filepath.Join(issued, "certificate.pem")} {
		data, e := os.ReadFile(certificatePath)
		if e != nil {
			t.Fatal(e)
		}
		block, _ := pem.Decode(data)
		if block == nil {
			t.Fatal("certificate missing")
		}
		sum := sha256.Sum256(block.Bytes)
		prepared, completed := events[i*2], events[i*2+1]
		if !prepared.Accepted || !completed.Accepted || completed.Subject != hex.EncodeToString(sum[:]) || completed.JobID != prepared.Subject {
			t.Fatal("issuer audit is not linked to actual public result")
		}
	}
	output.Reset()
	if err := run(context.Background(), []string{"pki-ca-init", "--recipient", filepath.Join(keys, "recipient.txt"), "--out", filepath.Join(root, "unaudited")}, &output); err == nil || output.Len() != 0 {
		t.Fatal("unaudited CA permitted")
	}
	if _, err := os.Stat(filepath.Join(root, "unaudited")); !os.IsNotExist(err) {
		t.Fatal("unaudited operation accessed output")
	}
	identity, err := os.ReadFile(filepath.Join(keys, "identity.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(output.String(), strings.TrimSpace(string(identity))) || strings.Contains(output.String(), "PRIVATE KEY") || strings.Contains(output.String(), "AGE-SECRET-KEY") {
		t.Fatal("secret in command output")
	}
	output.Reset()
	if err := run(context.Background(), commands[0], &output); err == nil || output.Len() != 0 {
		t.Fatal("overwrite reported success")
	}
	for _, args := range [][]string{{"secret-key-init", "--out", "relative"}, {"pki-request", "--out", filepath.Join(root, "missing")}, {"secret-key-init", "--out", filepath.Join(root, "invalid"), "--secret", string(identity)}} {
		err := run(context.Background(), args, &output)
		if err == nil || strings.Contains(err.Error(), strings.TrimSpace(string(identity))) || output.Len() != 0 {
			t.Fatal("invalid arguments/secret output")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	args := []string{"secret-key-init", "--out", filepath.Join(root, "cancelled")}
	if err := run(ctx, args, &output); err == nil {
		t.Fatal("ignored cancellation")
	}
	if _, err := os.Lstat(args[2]); !os.IsNotExist(err) {
		t.Fatal("cancelled output created")
	}
}

func TestTwoTierPKICommands(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("native private file protection unqualified")
	}
	root := t.TempDir()
	auditDir := filepath.Join(root, "issuer-state")
	st, e := state.Initialize(context.Background(), auditDir)
	if e != nil {
		t.Fatal(e)
	}
	st.Close()
	offline, appliance := filepath.Join(root, "offline-keys"), filepath.Join(root, "appliance-keys")
	rootCA, request, issued := filepath.Join(root, "root"), filepath.Join(root, "intermediate-request"), filepath.Join(root, "intermediate")
	commands := [][]string{
		{"secret-key-init", "--out", offline},
		{"secret-key-init", "--out", appliance},
		{"pki-root-init", "--audit-dir", auditDir, "--recipient", filepath.Join(offline, "recipient.txt"), "--out", rootCA},
		{"pki-intermediate-request", "--recipient", filepath.Join(appliance, "recipient.txt"), "--out", request},
		{"pki-intermediate-issue", "--audit-dir", auditDir, "--authority", rootCA, "--identity", filepath.Join(offline, "identity.txt"), "--request", filepath.Join(request, "request.pem"), "--out", issued},
	}
	var output bytes.Buffer
	for _, args := range commands {
		if err := run(context.Background(), args, &output); err != nil {
			t.Fatal(args[0], err)
		}
	}
	if strings.Contains(output.String(), "PRIVATE KEY") || strings.Contains(output.String(), "AGE-SECRET-KEY") {
		t.Fatal("secret in command output")
	}
	st, e = state.Open(context.Background(), auditDir)
	if e != nil {
		t.Fatal(e)
	}
	events, e := st.VaultAudit(context.Background(), state.LocalVaultCaller())
	st.Close()
	if e != nil || len(events) != 4 {
		t.Fatal("two-tier issuer audit incomplete", e)
	}
	for i, certificatePath := range []string{filepath.Join(rootCA, "ca.pem"), filepath.Join(issued, "intermediate.pem")} {
		data, e := os.ReadFile(certificatePath)
		if e != nil {
			t.Fatal(e)
		}
		block, _ := pem.Decode(data)
		sum := sha256.Sum256(block.Bytes)
		if completed := events[i*2+1]; !completed.Accepted || completed.Subject != hex.EncodeToString(sum[:]) {
			t.Fatal("two-tier audit not linked to the certificate")
		}
	}
	// Without an audit state the root is never created.
	if err := run(context.Background(), []string{"pki-root-init", "--recipient", filepath.Join(offline, "recipient.txt"), "--out", filepath.Join(root, "unaudited")}, &output); err == nil {
		t.Fatal("unaudited root permitted")
	}
}
