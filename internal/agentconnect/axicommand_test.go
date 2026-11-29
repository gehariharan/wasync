package agentconnect

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestAxiCommandPrefersWatsagentAxiAndStillFindsOlderNames(t *testing.T) {
	dir := t.TempDir()
	put := func(name string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	self := put("watsagent")
	e := Env{GOOS: "linux", Self: self, LookPath: func(string) (string, error) { return "", errors.New("not on PATH") }}
	if got := e.AxiCommand(); got != "" {
		t.Fatalf("nothing installed: %q", got)
	}
	whatsapp := put("whatsapp-axi")
	if got := e.AxiCommand(); got != whatsapp {
		t.Fatalf("only whatsapp-axi: %q", got)
	}
	wasync := put("wasync-axi")
	if got := e.AxiCommand(); got != wasync {
		t.Fatalf("wasync-axi beside whatsapp-axi: %q", got)
	}
	watsagent := put("watsagent-axi")
	if got := e.AxiCommand(); got != watsagent {
		t.Fatalf("watsagent-axi beside the older names: %q", got)
	}
	onPath := filepath.Join(t.TempDir(), "watsagent-axi")
	e = Env{GOOS: "linux", LookPath: func(name string) (string, error) {
		if name == "watsagent-axi" {
			return onPath, nil
		}
		return "/usr/bin/" + name, nil
	}}
	if got := e.AxiCommand(); got != onPath {
		t.Fatalf("PATH lookup: %q", got)
	}
}
