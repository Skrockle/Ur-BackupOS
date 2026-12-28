package agentwire

import (
	"testing"
	"time"
)

func TestAgentBuilt(t *testing.T) {
	built := time.Date(2026, 12, 28, 11, 54, 3, 0, time.FixedZone("", 3600))
	if got := AgentBuilt(UserAgent(built)); !got.Equal(built) {
		t.Fatal("time changed", got)
	}
	for _, header := range []string{"", UserAgent(time.Time{}), "Go-http-client/1.1", "Ur-BackupOS-agent/", "Ur-BackupOS-agent/20261228", "x Ur-BackupOS-agent/20261228T105403Z", "Ur-BackupOS-agent/20261228T105403Z x"} {
		if !AgentBuilt(header).IsZero() {
			t.Fatal("accepted", header)
		}
	}
}
