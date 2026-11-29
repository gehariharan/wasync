package installhint

import "testing"

func TestCoreCommandUsesSupportedPlatformPackage(t *testing.T) {
	for _, tc := range []struct{ os, operation, want string }{
		{"linux", "install", tap + "brew install --formula gehariharan/tap/watsagent"},
		{"linux", "upgrade", tap + "(brew upgrade --formula gehariharan/tap/watsagent; brew upgrade --formula gehariharan/tap/wasync)"},
		{"darwin", "install", tap + "brew install --cask gehariharan/tap/watsagent"},
		{"darwin", "upgrade", tap + "(brew upgrade --cask gehariharan/tap/watsagent; brew upgrade --cask gehariharan/tap/wasync)"},
		{"windows", "install", "download the matching Watsagent archive from https://github.com/gehariharan/wasync/releases"},
	} {
		if got := CoreCommand(tc.os, tc.operation); got != tc.want {
			t.Errorf("%s %s: got %q; want %q", tc.os, tc.operation, got, tc.want)
		}
	}
}

func TestUpgradeHelpSaysAMissingPackageIsFine(t *testing.T) {
	cmd := CoreCommand("darwin", "upgrade")
	want := "upgrade Watsagent: " + cmd + " (a line that says a package is not installed is fine)"
	if got := UpgradeHelp(cmd); got != want {
		t.Errorf("got %q; want %q", got, want)
	}
	download := CoreCommand("windows", "upgrade")
	if got := UpgradeHelp(download); got != "upgrade Watsagent: "+download {
		t.Errorf("a download hint needs no note: %q", got)
	}
}
