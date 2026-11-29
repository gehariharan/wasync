package entry

import "testing"

func TestLegacyName(t *testing.T) {
	for argv0, want := range map[string]string{
		"whatsapp-axi":                       "whatsapp-axi",
		"/opt/homebrew/bin/whatsapp-axi":     "whatsapp-axi",
		`C:\wasync\WhatsApp-AXI.exe`:         "whatsapp-axi",
		"wasync-axi":                         "wasync-axi",
		"/usr/local/bin/wasync-axi":          "wasync-axi",
		`C:\wasync\wasync-axi.exe`:           "wasync-axi",
		"watsagent-axi":                      "",
		"/opt/homebrew/bin/watsagent-axi":    "",
		`C:\Watsagent\watsagent-axi.exe`:     "",
		"/tmp/go-build123/exe/whatsapp-axi2": "",
	} {
		if got := legacyName(argv0); got != want {
			t.Errorf("%q: got %q, want %q", argv0, got, want)
		}
	}
}
