package service

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoginItemsUnderThePreviousNameAreSeenAndRemoved(t *testing.T) {
	if Label != "com.watsagent.serve" || AppLabel != "com.watsagent.app" {
		t.Fatalf("login item names are %q and %q", Label, AppLabel)
	}
	for _, tc := range []struct {
		legacy string
		m      interface {
			Manager
			Reader
		}
	}{
		{"com.wasync.serve.plist", launchAgent{}},
		{"com.wasync.app.plist", appAgent{}},
	} {
		t.Run(tc.legacy, func(t *testing.T) {
			home := t.TempDir()
			var ran []string
			var m interface {
				Manager
				Reader
			}
			switch tc.m.(type) {
			case launchAgent:
				m = launchAgent{Home: home, Run: func(name string, args ...string) error {
					ran = append(ran, name+" "+strings.Join(args, " "))
					return nil
				}}
			default:
				m = appAgent{Home: home}
			}
			spec := Spec{Exe: "/Applications/wasync.app/Contents/MacOS/wasync", DataDir: "/Users/a/Library/Application Support/wasync"}
			dir := filepath.Join(home, "Library", "LaunchAgents")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			old := filepath.Join(dir, tc.legacy)
			if err := os.WriteFile(old, []byte(plist(spec)), 0o644); err != nil {
				t.Fatal(err)
			}
			if on, err := m.Installed(); err != nil || !on {
				t.Fatalf("an item under the previous name is installed: %v %v", on, err)
			}
			if got, err := m.Read(); err != nil || got.Exe != spec.Exe || got.DataDir != spec.DataDir {
				t.Fatalf("read %+v, %v", got, err)
			}
			if err := m.Uninstall(); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(old); !os.IsNotExist(err) {
				t.Fatalf("uninstall left %s: %v", tc.legacy, err)
			}
			if on, _ := m.Installed(); on {
				t.Fatal("still installed after uninstall")
			}
			if _, ok := tc.m.(launchAgent); ok && !strings.Contains(strings.Join(ran, "\n"), "/com.wasync.serve") {
				t.Fatalf("the running item under the previous name was not stopped: %q", ran)
			}
		})
	}
}
