// Package brand holds the public names watsagent-axi prints. It mirrors the
// root module's internal/brand, which this module cannot import.
package brand

const (
	// DisplayName is the product name a person sees.
	DisplayName = "Watsagent"
	// Command is the core command a person runs.
	Command = "watsagent"
	// LegacyCommand is the core command older installs have.
	LegacyCommand = "wasync"
	// AxiCommand is the agent command a person runs.
	AxiCommand = "watsagent-axi"
)

// LegacyAxiCommands are older names of AxiCommand. They still work.
var LegacyAxiCommands = []string{"wasync-axi", "whatsapp-axi"}
