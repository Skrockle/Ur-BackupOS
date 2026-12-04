// Package cli exposes read-only checks of the initial safety models.
package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"ur-backupos/internal/archives"
	"ur-backupos/internal/buildinfo"
	"ur-backupos/internal/clients"
	"ur-backupos/internal/storage"
)

const maxJSONBytes = 1 << 20

// Run reads explicit JSON input files. It never executes a storage or backup plan.
func Run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 1 && args[0] == "--version" {
		if err := json.NewEncoder(stdout).Encode(buildinfo.Current("urbackupos-check")); err != nil {
			fmt.Fprintln(stderr, "error writing version")
			return 1
		}
		return 0
	}
	if len(args) != 2 || (args[0] != "storage-plan" && args[0] != "rustfs-inventory" && args[0] != "archive-closure" && args[0] != "client-check" && args[0] != "appliance-plan" && args[0] != "appliance-bundle" && args[0] != "appliance-bundle-verify" && args[0] != "appliance-bundle-signatures") {
		fmt.Fprintln(stderr, "usage: urbackupos-check {storage-plan|rustfs-inventory|archive-closure|client-check|appliance-plan|appliance-bundle|appliance-bundle-verify|appliance-bundle-signatures} <input.json>")
		return 2
	}
	result, err := evaluate(args[0], args[1])
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	encoder := json.NewEncoder(stdout)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(result); err != nil {
		fmt.Fprintln(stderr, "error writing result:", err)
		return 1
	}
	return 0
}

func evaluate(command, path string) (any, error) {
	switch command {
	case "appliance-plan":
		var request storage.ApplianceRequest
		if err := readJSON(path, &request); err != nil {
			return nil, err
		}
		return storage.PlanAppliance(request)
	case "appliance-bundle":
		var request storage.ApplianceBundleRequest
		if err := readJSON(path, &request); err != nil {
			return nil, err
		}
		return storage.BundleAppliance(request)
	case "appliance-bundle-verify":
		var request storage.ApplianceBundleVerifyRequest
		if err := readJSON(path, &request); err != nil {
			return nil, err
		}
		return storage.VerifyApplianceBundle(request)
	case "appliance-bundle-signatures":
		var request storage.ApplianceBundleSignedRequest
		if err := readJSON(path, &request); err != nil {
			return nil, err
		}
		return storage.VerifyApplianceBundleSignatures(request)
	case "storage-plan":
		var input struct {
			Disks []storage.Disk `json:"disks"`
		}
		if err := readJSON(path, &input); err != nil {
			return nil, err
		}
		return storage.BuildPlan(input.Disks)
	case "rustfs-inventory":
		var input storage.RustFSInventory
		if err := readJSON(path, &input); err != nil {
			return nil, err
		}
		return storage.PreviewRustFS(input)
	case "archive-closure":
		var input struct {
			Points    []archives.Point `json:"points"`
			Requested []string         `json:"requested"`
		}
		if err := readJSON(path, &input); err != nil {
			return nil, err
		}
		points, err := archives.Closure(input.Points, input.Requested)
		if err != nil {
			return nil, err
		}
		return struct {
			RequiredPoints []string `json:"required_points"`
		}{points}, nil
	case "client-check":
		var input struct {
			Report        clients.Report        `json:"report"`
			Qualification clients.Qualification `json:"qualification"`
		}
		if err := readJSON(path, &input); err != nil {
			return nil, err
		}
		if err := clients.CheckBackup(input.Report, input.Qualification); err != nil {
			return nil, err
		}
		return struct {
			Ready bool `json:"ready"`
		}{true}, nil
	default:
		return nil, errors.New("unknown command")
	}
}

func readJSON(path string, destination any) error {
	// Reject a FIFO before Open can wait indefinitely for a writer.
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("JSON input must be a regular file")
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err = file.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("JSON input must be a regular file")
	}
	if info.Size() > maxJSONBytes {
		return errors.New("JSON input exceeds 1 MiB")
	}
	data, err := io.ReadAll(io.LimitReader(file, maxJSONBytes+1))
	if err != nil {
		return err
	}
	if len(data) > maxJSONBytes {
		return errors.New("JSON input exceeds 1 MiB")
	}
	if err := validateFields(data); err != nil {
		return fmt.Errorf("invalid JSON input: %w", err)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return fmt.Errorf("invalid JSON input: %w", err)
	}
	return nil
}
