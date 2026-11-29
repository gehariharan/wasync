// Package brand is the public name. Change brand.json and these constants
// together; packaging, the site and the docs read the same words. The legacy
// names are the installed product this release moves away from, not the name
// to swap.
package brand

const (
	// DisplayName is the app and installer name a person sees.
	DisplayName = "Watsagent"
	// Command is the command a person runs.
	Command = "watsagent"
	// AxiCommand is the agent command a person runs.
	AxiCommand = "watsagent-axi"
	// DataDir is the new data-folder name.
	DataDir = "watsagent"
	// SitePath is the path on gehariharan.com, without slashes.
	SitePath = "watsagent"
	// AssetPrefix is the release-file prefix the release after this one uses.
	AssetPrefix = "watsagent"

	// LegacyCommand still works, and tells the person the new command.
	LegacyCommand = "wasync"
	// LegacyAxiCommand still works, and tells the person the new agent command.
	LegacyAxiCommand = "wasync-axi"
	// HiddenAxiCommand is the older agent command. It still works. It is not
	// a name the site, Homebrew or the docs offer.
	HiddenAxiCommand = "whatsapp-axi"
	// LegacyDataDir is the data-folder name already installed. It stays a
	// source the new folder moves from, including after a later rename.
	LegacyDataDir = "wasync"
	// LegacyAssetPrefix is the release-file prefix this release still publishes,
	// so copies already installed can find it.
	LegacyAssetPrefix = "wasync"
)

// Notice is the one line an old command prints before it does the new command's work.
func Notice(old, next string) string {
	return old + " is now " + next
}
