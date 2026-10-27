package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestOfflinePKICommands(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("native private file protection unqualified")
	}
	root := t.TempDir()
	keys, ca, request, issued := filepath.Join(root, "keys"), filepath.Join(root, "ca"), filepath.Join(root, "request"), filepath.Join(root, "issued")
	commands := [][]string{
		{"secret-key-init", "--out", keys},
		{"pki-ca-init", "--recipient", filepath.Join(keys, "recipient.txt"), "--out", ca},
		{"pki-request", "--recipient", filepath.Join(keys, "recipient.txt"), "--out", request},
		{"pki-issue", "--authority", ca, "--identity", filepath.Join(keys, "identity.txt"), "--request", filepath.Join(request, "request.pem"), "--out", issued},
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
