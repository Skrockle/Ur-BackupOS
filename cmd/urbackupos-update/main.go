// urbackupos-update is the native, explicitly enabled development updater.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/theupdateframework/go-tuf/v2/metadata/fetcher"

	"ur-backupos/internal/buildinfo"
	"ur-backupos/internal/strictjson"
	"ur-backupos/internal/updates"
)

type configuration struct {
	Enabled     bool   `json:"enabled"`
	Source      string `json:"source"`
	InstallDir  string `json:"install_dir"`
	TrustedRoot string `json:"trusted_root"`
	TokenFile   string `json:"token_file"`
}

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "update:", err)
		os.Exit(1)
	}
}

func run(args []string, out io.Writer) error {
	if len(args) == 1 && args[0] == "--version" {
		return json.NewEncoder(out).Encode(buildinfo.Current("urbackupos-update"))
	}
	if len(args) == 0 || (args[0] != "sync" && args[0] != "rollback") {
		return errors.New("usage: urbackupos-update {sync|rollback} --config <private-config.json>")
	}
	flags := flag.NewFlagSet("update", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	configPath := flags.String("config", "", "owner-only development configuration")
	if flags.Parse(args[1:]) != nil || flags.NArg() != 0 || *configPath == "" {
		return errors.New("invalid update arguments")
	}
	data, err := updates.ReadLocal(*configPath, 16<<10, true)
	if err != nil {
		return err
	}
	var config configuration
	if strictjson.Decode(data, &config) != nil || !filepath.IsAbs(config.InstallDir) || !filepath.IsAbs(config.TrustedRoot) {
		return errors.New("invalid private development update configuration")
	}
	if args[0] == "rollback" {
		if err = updates.Rollback(config.InstallDir); err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, "Previous verified development program set activated; remote trust history preserved.")
		return err
	}
	if !config.Enabled {
		return errors.New("development updates are not explicitly enabled")
	}
	root, err := updates.ReadLocal(config.TrustedRoot, 64<<10, false)
	if err != nil {
		return err
	}
	token := os.Getenv("GH_TOKEN")
	if config.Source == "gitea" {
		token = os.Getenv("GITEA_TOKEN")
	}
	if config.TokenFile != "" {
		if !filepath.IsAbs(config.TokenFile) {
			return errors.New("token file must be an absolute protected path")
		}
		value, err := updates.ReadLocal(config.TokenFile, 512, true)
		if err != nil {
			return err
		}
		token = strings.TrimSpace(string(value))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	source, err := newDevelopmentSource(ctx, config.Source, token)
	if err != nil {
		return err
	}
	result, err := updates.Sync(config.InstallDir, root, runtime.GOOS+"-"+runtime.GOARCH, source)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(result)
}

func newDevelopmentSource(ctx context.Context, name, token string) (fetcher.Fetcher, error) {
	switch name {
	case "", "github":
		return updates.NewGitHubSource(ctx, token)
	case "gitea":
		return updates.NewGiteaSource(ctx, token)
	default:
		return nil, errors.New("unsupported development update source")
	}
}
