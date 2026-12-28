package agentwire

import (
	"strings"
	"time"
)

const (
	agentProduct = "Ur-BackupOS-agent"
	versionTime  = "20060102T150405Z"
)

// UserAgent names the commit time of the agent, so that the server can point
// out computers with an older one. An unknown time leaves the name alone.
func UserAgent(built time.Time) string {
	if built.IsZero() {
		return agentProduct
	}
	return agentProduct + "/" + built.UTC().Format(versionTime)
}

// AgentBuilt returns the commit time from UserAgent. Agents before this field
// and anything else give the zero time.
func AgentBuilt(header string) time.Time {
	text, ok := strings.CutPrefix(header, agentProduct+"/")
	if !ok {
		return time.Time{}
	}
	built, err := time.Parse(versionTime, text)
	if err != nil {
		return time.Time{}
	}
	return built
}
