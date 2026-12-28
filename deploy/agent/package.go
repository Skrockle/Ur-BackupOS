// Package agentfiles holds the files that go to a computer next to the programs.
package agentfiles

import _ "embed"

var (
	//go:embed urbackupos-agent@.service
	Unit []byte
	//go:embed LICENSE-restic.txt
	ResticLicence []byte
)
