package clients

import (
	"errors"
	"testing"
)

func completeReport(os, arch string) Report {
	return Report{
		ProtocolVersion: 1,
		OS:              os, Arch: arch,
		Capabilities: []string{
			"encrypted_transport", "encrypted_content", "deduplication", "compression",
			"file_backup", "source_access", "macos_metadata",
		},
	}
}

func TestMacRequiresServerQualification(t *testing.T) {
	for _, arch := range []string{"arm64", "amd64"} {
		t.Run(arch, func(t *testing.T) {
			report := completeReport("darwin", arch)
			policy := Qualification{Required: []string{"file_backup", "source_access", "macos_metadata"}}
			if err := CheckBackup(report, policy); !errors.Is(err, ErrUnqualified) {
				t.Fatalf("unqualified Mac must be blocked, got %v", err)
			}
			policy.Approved = true
			if err := CheckBackup(report, policy); err != nil {
				t.Fatalf("qualified Mac satisfying policy must be accepted: %v", err)
			}
		})
	}
}

func TestBackupRequiresEverySecurityAndReductionCapability(t *testing.T) {
	for _, missing := range []string{"encrypted_transport", "encrypted_content", "deduplication", "compression"} {
		t.Run(missing, func(t *testing.T) {
			report := completeReport("linux", "amd64")
			var present []string
			for _, capability := range report.Capabilities {
				if capability != missing {
					present = append(present, capability)
				}
			}
			report.Capabilities = present
			if err := CheckBackup(report, Qualification{Approved: true}); !errors.Is(err, ErrMissingCapability) {
				t.Fatalf("missing %s must block backup, got %v", missing, err)
			}
		})
	}
}

func TestBackupRejectsMissingSelectedSourceAccess(t *testing.T) {
	report := completeReport("darwin", "arm64")
	report.Capabilities = []string{"encrypted_transport", "encrypted_content", "deduplication", "compression", "file_backup"}
	err := CheckBackup(report, Qualification{Approved: true, Required: []string{"file_backup", "source_access"}})
	if !errors.Is(err, ErrMissingCapability) {
		t.Fatalf("absent source access must block backup, got %v", err)
	}
}

func TestBackupRejectsUnknownPlatformsAndProtocols(t *testing.T) {
	for _, tc := range []struct {
		name   string
		report Report
		want   error
	}{
		{"unknown OS", completeReport("ios", "arm64"), ErrUnsupportedPlatform},
		{"unknown architecture", completeReport("darwin", "386"), ErrUnsupportedPlatform},
		{"missing platform", completeReport("", ""), ErrUnsupportedPlatform},
		{"old protocol", Report{ProtocolVersion: 0, OS: "linux", Arch: "amd64"}, ErrProtocol},
		{"new protocol", Report{ProtocolVersion: 2, OS: "linux", Arch: "amd64"}, ErrProtocol},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := CheckBackup(tc.report, Qualification{Approved: true}); !errors.Is(err, tc.want) {
				t.Fatalf("want %v, got %v", tc.want, err)
			}
		})
	}
}

func TestUnknownReportedCapabilityDoesNotSatisfyUnknownRequirement(t *testing.T) {
	report := completeReport("windows", "amd64")
	report.Capabilities = append(report.Capabilities, "future_magic")
	if err := CheckBackup(report, Qualification{Approved: true, Required: []string{"file_backup"}}); err != nil {
		t.Fatalf("unknown report extension must not block known functionality: %v", err)
	}
	if err := CheckBackup(report, Qualification{Approved: true, Required: []string{"future_magic"}}); !errors.Is(err, ErrInvalidRequirement) {
		t.Fatalf("unknown server requirement must not be granted from a claim, got %v", err)
	}
}
