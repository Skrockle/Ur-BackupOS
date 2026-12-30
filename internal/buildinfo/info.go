// Package buildinfo provides one build identity contract for all our programs.
package buildinfo

import (
	"runtime/debug"
	"time"
)

type Info struct {
	Component string `json:"component"`
	Commit    string `json:"commit"`
	Modified  bool   `json:"modified"`
	// Time is the time of the commit, zero if unknown.
	Time time.Time `json:"-"`
}

func Current(component string) Info {
	info := Info{Component: component, Commit: "unknown", Modified: true}
	if build, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range build.Settings {
			switch setting.Key {
			case "vcs.revision":
				info.Commit = setting.Value
			case "vcs.time":
				info.Time, _ = time.Parse(time.RFC3339, setting.Value)
			case "vcs.modified":
				info.Modified = setting.Value != "false"
			}
		}
	}
	return info
}
