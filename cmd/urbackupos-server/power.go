package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"path/filepath"
	"time"
	"ur-backupos/internal/power"
	"ur-backupos/internal/state"
)

func runPowerPreview(ctx context.Context, args []string, out io.Writer) (result error) {
	flags := flag.NewFlagSet("power-preview", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	dir := flags.String("dir", "", "absolute private state directory")
	mode := flags.String("mode", string(power.Disabled), "disabled, suspend or poweroff; preview only")
	if flags.Parse(args[1:]) != nil || flags.NArg() != 0 || !filepath.IsAbs(*dir) || (*mode != string(power.Disabled) && *mode != string(power.Suspend) && *mode != string(power.Poweroff)) {
		return errors.New("invalid power preview arguments")
	}
	s, err := state.OpenInspection(ctx, *dir)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, s.Close()) }()
	observation, err := s.PowerObservation(ctx, time.Now().UTC())
	if err != nil {
		return err
	}
	preview := power.Evaluate(time.Now().UTC(), power.Defaults(power.Mode(*mode)), observation, power.Evidence{})
	// This process has neither host evidence nor an admission/wake reservation.
	// No flags can populate those facts or turn the preview into execution.
	if err = s.Close(); err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(preview)
}
