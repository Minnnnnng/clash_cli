package version

import (
	"fmt"
	"runtime"
	"runtime/debug"
	"strings"
)

// Build-time metadata overridable via -ldflags "-X clashctl/internal/version.<Var>=...".
var (
	Version   = "dev"
	Commit    = ""
	BuildDate = ""
)

// Info describes build and runtime metadata for clashctl.
type Info struct {
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	BuildDate string `json:"build_date"`
	Dirty     bool   `json:"dirty"`
	GoVersion string `json:"go_version"`
	Platform  string `json:"platform"`
}

// Current returns the resolved version and build metadata for the running binary.
func Current() Info {
	bi, _ := debug.ReadBuildInfo()
	return resolve(Version, Commit, BuildDate, bi)
}

// Short returns the concise version string suitable for --version and UI badges.
func (i Info) Short() string {
	return i.Version
}

func resolve(ver, commit, buildDate string, bi *debug.BuildInfo) Info {
	ver = strings.TrimSpace(ver)
	commit = strings.TrimSpace(commit)
	buildDate = strings.TrimSpace(buildDate)

	var vcsRev, vcsTime, vcsModified string
	if bi != nil {
		for _, s := range bi.Settings {
			switch s.Key {
			case "vcs.revision":
				vcsRev = strings.TrimSpace(s.Value)
			case "vcs.time":
				vcsTime = strings.TrimSpace(s.Value)
			case "vcs.modified":
				vcsModified = strings.TrimSpace(s.Value)
			}
		}
	}

	rawCommit := commit
	if rawCommit == "" {
		rawCommit = vcsRev
	}
	shortCommit := shortenCommit(rawCommit)
	if shortCommit == "" {
		shortCommit = "unknown"
	}

	resolvedDate := buildDate
	if resolvedDate == "" {
		resolvedDate = vcsTime
	}
	if resolvedDate == "" {
		resolvedDate = "unknown"
	}

	dirty := strings.HasSuffix(ver, "-dirty") || vcsModified == "true"

	resolvedVer := ver
	if resolvedVer == "" || resolvedVer == "dev" {
		if shortCommit != "unknown" {
			resolvedVer = fmt.Sprintf("dev+%s", shortCommit)
			if dirty {
				resolvedVer += "-dirty"
			}
		} else {
			resolvedVer = "dev"
		}
	}

	return Info{
		Version:   resolvedVer,
		Commit:    shortCommit,
		BuildDate: resolvedDate,
		Dirty:     dirty,
		GoVersion: runtime.Version(),
		Platform:  runtime.GOOS + "/" + runtime.GOARCH,
	}
}

func shortenCommit(rev string) string {
	rev = strings.TrimSpace(rev)
	if len(rev) > 7 {
		return rev[:7]
	}
	return rev
}
