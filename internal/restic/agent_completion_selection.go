package restic

// AgentSelection is the exact, separately supplied expected contents of one
// execution. A status message or the backup itself cannot supply this value.
// This type describes input to an internal read-only verifier, not authority.
type AgentSelection struct {
	Format                                              int
	Instance, JobID, ExecutionID                        string
	PolicyID, SourceID, RepositoryID, NativeRepositoryID string
	Entries                                             []AgentSelectionEntry
}

// AgentSelectionEntry names a root-relative regular file, directory or link.
// The entry paths must be unique and list all non-root nodes, including parents.
type AgentSelectionEntry struct {
	Path, Kind, LinkTarget, ContentSHA256 string
	Size                                 uint64
}

type AgentSelectionVerification struct {
	Snapshot        VerifiedAgentSnapshot
	SelectionDigest string
}
