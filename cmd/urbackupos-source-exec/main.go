package main

import (
	"context"
	"encoding/json"
	"os"
	"os/signal"
	"syscall"
	"ur-backupos/internal/buildinfo"
	"ur-backupos/internal/sourceexec"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		if json.NewEncoder(os.Stdout).Encode(buildinfo.Current("urbackupos-source-exec")) != nil {
			os.Exit(1)
		}
		return
	}
	if len(os.Args) != 2 {
		os.Exit(126)
	}
	if os.Args[1] == "--restore-worker" {
		os.Exit(sourceexec.RestoreWorker())
	}
	if os.Args[1] == "--worker" {
		os.Exit(sourceexec.Worker())
	}
	if os.Args[1] == "--manifest-worker" {
		os.Exit(sourceexec.ManifestWorker())
	}
	if os.Args[1] != "run" && os.Args[1] != "run-owned" && os.Args[1] != "restore-owned" && os.Args[1] != "manifest" {
		os.Exit(126)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if os.Args[1] == "restore-owned" {
		os.Exit(sourceexec.RestoreRunOwned(ctx))
	}
	if os.Args[1] == "manifest" {
		os.Exit(sourceexec.RunManifest(ctx))
	}
	if os.Args[1] == "run-owned" {
		os.Exit(sourceexec.RunOwned(ctx))
	}
	os.Exit(sourceexec.Run(ctx))
}
