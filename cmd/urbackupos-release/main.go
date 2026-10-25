// urbackupos-release is the separate offline/bootstrap and CI signing tool.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"ur-backupos/internal/updates"
)

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "release:", err)
		os.Exit(1)
	}
}

func run(args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("expected init or publish")
	}
	flags := flag.NewFlagSet("release", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	destination := flags.String("out", "", "new output directory")
	rootFile := flags.String("root", "", "trusted public root")
	keysFile := flags.String("keys-file", "", "owner-only online key file")
	dist := flags.String("dist", "", "tested binary directory")
	version := flags.Int64("version", 0, "monotonic workflow sequence")
	commit := flags.String("commit", "", "tested full Git revision")
	if err := flags.Parse(args[1:]); err != nil || flags.NArg() != 0 || *destination == "" {
		return errors.New("invalid release arguments")
	}
	switch args[0] {
	case "init":
		if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
			return errors.New("offline key initialization currently requires Linux or macOS")
		}
		if err := os.Mkdir(*destination, 0700); err != nil {
			return errors.New("key directory must be new")
		}
		trust, err := updates.Initialize(time.Now())
		if err != nil {
			return err
		}
		for name, data := range map[string][]byte{"1.root.json": trust.Root, "root-private.key": trust.RootKey, "online-keys.key": trust.OnlineKeys} {
			if err := writeNew(filepath.Join(*destination, name), data); err != nil {
				return err
			}
		}
		_, err = fmt.Fprintln(out, "Created public root and separate offline/online key files. Keep the offline key outside CI.")
		return err
	case "publish":
		root, err := updates.ReadLocal(*rootFile, 64<<10, false)
		if err != nil {
			return err
		}
		keys, err := updates.ReadLocal(*keysFile, 4096, true)
		if err != nil {
			return err
		}
		files := map[string][]byte{}
		var total int64
		for _, platform := range updates.Platforms() {
			for _, component := range updates.Components() {
				name, _ := updates.TargetName(component, platform)
				data, err := updates.ReadLocal(filepath.Join(*dist, name), updates.MaxBinaryBytes, false)
				if err != nil {
					return err
				}
				total += int64(len(data))
				if total > 512<<20 {
					return errors.New("release exceeds total size limit")
				}
				files[name] = data
			}
		}
		feed, err := updates.BuildFeed(root, keys, *version, *commit, files, time.Now())
		if err != nil {
			return err
		}
		if err := os.Mkdir(*destination, 0700); err != nil {
			return errors.New("feed directory must be new")
		}
		for name, data := range feed {
			if err := writeNew(filepath.Join(*destination, name), data); err != nil {
				return err
			}
		}
		_, err = fmt.Fprintln(out, "Signed development feed created; no installation performed.")
		return err
	default:
		return errors.New("expected init or publish")
	}
}

func writeNew(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return errors.New("create release output")
	}
	_, writeErr := f.Write(data)
	syncErr := f.Sync()
	closeErr := f.Close()
	if errors.Join(writeErr, syncErr, closeErr) != nil {
		return errors.New("persist release output")
	}
	return nil
}
