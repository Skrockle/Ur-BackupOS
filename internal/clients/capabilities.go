// Package clients checks backup requirements without assuming a client operating system.
package clients

import (
	"errors"
	"fmt"
)

var (
	ErrProtocol            = errors.New("unsupported agent protocol")
	ErrUnsupportedPlatform = errors.New("unknown client platform")
	ErrUnqualified         = errors.New("client release is not qualified by the server")
	ErrMissingCapability   = errors.New("required backup capability is unavailable")
	ErrInvalidRequirement  = errors.New("unknown required backup capability")
)

// Report describes observations from an enrolled agent, not permission to run a job.
type Report struct {
	ProtocolVersion int      `json:"protocol_version"`
	OS              string   `json:"os"`
	Arch            string   `json:"arch"`
	Capabilities    []string `json:"capabilities"`
}

// Qualification must come from the server's tested release matrix, never the agent.
type Qualification struct {
	Approved bool     `json:"approved"`
	Required []string `json:"required"`
}

// CheckBackup rejects an unqualified client or one missing a mandatory capability.
func CheckBackup(report Report, qualification Qualification) error {
	if report.ProtocolVersion != 1 {
		return ErrProtocol
	}
	switch report.OS + "/" + report.Arch {
	case "linux/amd64", "windows/amd64", "darwin/amd64", "darwin/arm64":
	default:
		return ErrUnsupportedPlatform
	}
	if !qualification.Approved {
		return ErrUnqualified
	}
	for _, capability := range qualification.Required {
		switch capability {
		case "encrypted_transport", "encrypted_content", "deduplication", "compression",
			"file_backup", "source_access", "consistent_snapshot", "posix_metadata",
			"windows_security", "macos_metadata",
			"db_postgresql", "db_mariadb", "db_mysql",
			"docker_inventory", "docker_app_backup", "docker_app_restore":
		default:
			return fmt.Errorf("%w: %s", ErrInvalidRequirement, capability)
		}
	}
	present := make(map[string]bool, len(report.Capabilities))
	for _, capability := range report.Capabilities {
		present[capability] = true
	}
	required := append([]string{"encrypted_transport", "encrypted_content", "deduplication", "compression"}, qualification.Required...)
	for _, capability := range required {
		if !present[capability] {
			return fmt.Errorf("%w: %s", ErrMissingCapability, capability)
		}
	}
	return nil
}
