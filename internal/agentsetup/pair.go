package agentsetup

// Pairing connects a computer without carrying files: the agent sends its
// request with the code of the command and polls until it gets its setup file.
const (
	PairPath        = "/pair/computer"
	PairProgramPath = "/pair/agent.tar"
	// MaxPairBytes bounds an answer, which may contain a setup file.
	MaxPairBytes = 2 * MaxSetupBytes
)

// PairState is what the appliance says to the computer.
type PairState string

const (
	PairAsk       PairState = "ask"       // the code is good, the request may come
	PairWait      PairState = "wait"      // another computer is being set up
	PairWorking   PairState = "working"   // storage and plan are being created
	PairStopped   PairState = "stopped"   // the setup stopped; the page continues it
	PairRescue    PairState = "rescue"    // the rescue bundle was not downloaded yet
	PairReady     PairState = "ready"     // the answer carries the setup file
	PairConnected PairState = "connected" // nothing left to do
	PairExpired   PairState = "expired"
	PairUsed      PairState = "used"    // the code belongs to another computer
	PairRefused   PairState = "refused" // name taken, no room, or rights withdrawn
	PairUnknown   PairState = "unknown"
)

// PairRequest without a request block only asks for the directory to check.
type PairRequest struct {
	Format  int    `json:"format"`
	Request string `json:"request"`
}

type PairAnswer struct {
	Format     int       `json:"format"`
	State      PairState `json:"state"`
	SourcePath string    `json:"source_path"`
	Setup      *Setup    `json:"setup"`
}
