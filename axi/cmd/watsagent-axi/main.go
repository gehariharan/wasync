// Command watsagent-axi is the agent-facing CLI. It reads the archive
// through its loopback API and never talks to WhatsApp or opens the archive itself.
package main

import "github.com/gehariharan/wasync/axi/internal/entry"

func main() { entry.Main() }
