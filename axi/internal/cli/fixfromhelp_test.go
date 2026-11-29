package cli

import (
	"testing"

	"github.com/gehariharan/wasync/axi/internal/installhint"
)

func TestFixFromAnUpgradeHelpIsTheCommandAlone(t *testing.T) {
	cmd := "brew tap --custom-remote gehariharan/tap https://github.com/gehariharan/wasync.git && (brew upgrade --cask gehariharan/tap/watsagent; brew upgrade --cask gehariharan/tap/wasync)"
	if got := fixFromHelp(installhint.UpgradeHelp(cmd), "fallback"); got != cmd {
		t.Errorf("got %q", got)
	}
}
