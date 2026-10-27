package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/state"
)

func TestOfflineIdentityCommandsKeepTokenOutOfOutput(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("state platform unqualified")
	}
	root := t.TempDir()
	ctx := context.Background()
	dir := filepath.Join(root, "state")
	s, err := state.Initialize(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.CreateSource(ctx, state.Source{ID: "nas", Kind: "qnap"}); err != nil {
		t.Fatal(err)
	}
	if err = s.CreateTarget(ctx, state.Target{ID: "repo", Kind: "local"}); err != nil {
		t.Fatal(err)
	}
	s.Close()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour)}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	ca, err = x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatal(err)
	}
	clientKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	client := &x509.Certificate{SerialNumber: big.NewInt(2), NotBefore: now.Add(-time.Minute), NotAfter: now.Add(30 * time.Minute), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	clientDER, err := x509.CreateCertificate(rand.Reader, client, ca, &clientKey.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	write := func(name string, data []byte) string {
		path := filepath.Join(root, name)
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	caFile := write("ca.pem", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}))
	certFile := write("agent.pem", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: clientDER}))
	cfg, _ := json.Marshal(map[string]any{"managed_identities": true, "state_dir": dir, "client_ca_file": caFile, "clients": []any{map[string]string{"fingerprint_sha256": strings.Repeat("0", 64), "role": "status"}}})
	cfgFile := write("server.json", cfg)
	request, _ := json.Marshal(map[string]any{"id": "agent", "role": "agent", "source_ids": []string{"nas"}, "repository_ids": []string{"repo"}, "certificate_file": certFile})
	requestFile := write("invite.json", request)
	output := &bytes.Buffer{}
	tokenFile := filepath.Join(root, "token")
	args := []string{"identity-invite", "--config", cfgFile, "--request", requestFile, "--token-out", tokenFile}
	if err = run(ctx, args, output); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(tokenFile)
	if err != nil || len(strings.TrimSpace(string(raw))) != 43 {
		t.Fatal("missing private token file", err)
	}
	info, err := os.Stat(tokenFile)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("unsafe token mode")
	}
	if strings.Contains(output.String(), strings.TrimSpace(string(raw))) || output.String() != "{\"invited\":true}\n" {
		t.Fatal("unexpected invitation output")
	}
	before := append([]byte(nil), raw...)
	output.Reset()
	if err = run(ctx, args, output); err == nil {
		t.Fatal("existing token file replaced")
	}
	after, _ := os.ReadFile(tokenFile)
	if !bytes.Equal(before, after) || output.Len() != 0 {
		t.Fatal("failed invitation changed output")
	}
	if err = run(ctx, []string{"identity-revoke", "--dir", dir, "--id", "agent"}, output); err != nil {
		t.Fatal(err)
	}
	output.Reset()
	if err = run(ctx, []string{"identity-audit", "--dir", dir}, output); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(output.String(), strings.TrimSpace(string(raw))) || !strings.Contains(output.String(), "identity.revoked") {
		t.Fatal("unsafe or incomplete audit export")
	}
}
