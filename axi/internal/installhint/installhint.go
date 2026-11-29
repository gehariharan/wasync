// Package installhint provides platform-specific commands for the local core.
package installhint

import (
	"runtime"
	"strings"
)

// NotInstalledNote says that one of the two upgrade commands may report a
// package that is not installed: copies from before the rename have only
// wasync, and new ones may have only watsagent.
const NotInstalledNote = "a line that says a package is not installed is fine"

// UpgradeHelp is the help line that tells a person to upgrade the core with cmd.
func UpgradeHelp(cmd string) string { return "upgrade Watsagent: " + Noted(cmd) }

// Noted adds NotInstalledNote to a Homebrew upgrade command.
func Noted(cmd string) string {
	if strings.Contains(cmd, "brew upgrade") {
		return cmd + " (" + NotInstalledNote + ")"
	}
	return cmd
}

const tap = "brew tap --custom-remote gehariharan/tap https://github.com/gehariharan/wasync.git && "

// CoreCommand describes a supported installation or upgrade on goos.
func CoreCommand(goos, operation string) string {
	switch goos {
	case "darwin", "linux":
		kind := " --cask "
		if goos == "linux" {
			kind = " --formula "
		}
		if operation == "upgrade" {
			return tap + "(brew upgrade" + kind + "gehariharan/tap/watsagent; brew upgrade" + kind + "gehariharan/tap/wasync)"
		}
		return tap + "brew " + operation + kind + "gehariharan/tap/watsagent"
	default:
		return "download the matching Watsagent archive from https://github.com/gehariharan/wasync/releases"
	}
}

func InstallCore() string { return CoreCommand(runtime.GOOS, "install") }
func UpgradeCore() string { return CoreCommand(runtime.GOOS, "upgrade") }
