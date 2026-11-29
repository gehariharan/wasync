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

func TestStartMovesALoginItemThatHasOnlyThePreviousName(t *testing.T) {
	home := t.TempDir()
	var ran []string
	l := launchAgent{Home: home, Run: func(name string, args ...string) error {
		ran = append(ran, name+" "+strings.Join(args, " "))
		if args[0] == "bootstrap" {
			if _, err := os.Stat(args[len(args)-1]); err != nil {
				t.Errorf("bootstrap of a missing file: %v", err)
			}
		}
		return nil
	}}
	// Start checks that both paths are absolute, so they must be absolute on every OS.
	spec := Spec{Exe: filepath.ToSlash(filepath.Join(t.TempDir(), "bin", "wasync")), DataDir: filepath.Join(t.TempDir(), "wasync")}
	dir := filepath.Join(home, "Library", "LaunchAgents")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(dir, "com.wasync.serve.plist")
	if err := os.WriteFile(old, []byte(plist(spec)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Start(l, spec); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("the item under the previous name is still there: %v", err)
	}
	got, err := readPlist(filepath.Join(dir, "com.watsagent.serve.plist"))
	if err != nil || got.Exe != spec.Exe || got.DataDir != spec.DataDir {
		t.Fatalf("the item under the new name starts %+v, %v", got, err)
	}
	last := ran[len(ran)-1]
	if !strings.HasPrefix(last, "launchctl bootstrap gui/") || !strings.HasSuffix(last, "com.watsagent.serve.plist") {
		t.Fatalf("ran %q", ran)
	}
}
