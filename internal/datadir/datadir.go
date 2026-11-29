// Package datadir decides where wasync keeps its data on each operating
// system, and moves the data once from where earlier versions kept it.
//
// Everything wasync keeps (the archive, the WhatsApp link, media, settings
// and credentials) lives in one private folder for each user:
//
//	macOS    ~/Library/Application Support/<brand.DataDir>
//	Windows  %LOCALAPPDATA%\<brand.DataDir> (the Microsoft Store edition: %USERPROFILE%\.<brand.DataDir>)
//	Linux    $XDG_DATA_HOME/<brand.DataDir>, normally ~/.local/share/<brand.DataDir>
//
// The folder named wasync is always a source, so a rename does not make
// anyone link WhatsApp again. Earlier versions also used %APPDATA%\wasync on
// Windows, which Windows copies between computers on managed profiles, and
// $XDG_CONFIG_HOME/wasync on Linux, which is meant for settings rather than
// data. Move copies such a folder to the new place, checks the copy and only
// then switches to it; the old folder is kept under a new name with a note
// saying where the data went, and the new folder gets a note saying where the
// old one is kept. On Windows the kept folder goes to %LOCALAPPDATA% too, so
// it stops roaming.
package datadir

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/gehariharan/wasync/internal/brand"
	"github.com/gehariharan/wasync/internal/buildinfo"
	"github.com/gehariharan/wasync/internal/processlock"
)

// Name is the data folder's name inside the per-user base folder.
const Name = brand.DataDir

// LegacyName is the data folder's name before this rename. It stays a source.
const LegacyName = brand.LegacyDataDir

// NoteFile is the note left in a folder the data was moved out of. A folder
// that has it is never used again.
const NoteFile = "MOVED-TO-NEW-FOLDER.txt"

// KeptNoteFile is the note in the data folder naming the old folder a move
// kept (see KeptCopy).
const KeptNoteFile = "OLD-FOLDER-KEPT.txt"

// Location is where wasync keeps its data by default on this computer.
type Location struct {
	// Dir is the standard per-user data folder.
	Dir string
	// Legacy is the previous data folder, or "" when there is none.
	Legacy string
	// Legacy2 is an older folder than Legacy, such as the roaming Windows
	// folder or the Linux config folder. Move tries Legacy first.
	Legacy2 string
	// KeepIn is the folder the old folder is moved into once the data is
	// moved, or "" to keep it beside where it was.
	KeepIn string
}

// System is the default location for this computer and build.
func System() (Location, error) {
	return Standard(runtime.GOOS, buildinfo.Distribution, os.Getenv)
}

// Standard is the default location for an operating system (a GOOS value)
// and distribution, reading the environment through getenv.
func Standard(goos, distribution string, getenv func(string) string) (Location, error) {
	switch goos {
	case "darwin":
		home := getenv("HOME")
		if home == "" {
			return Location{}, errors.New("$HOME is not defined")
		}
		base := filepath.Join(home, "Library", "Application Support")
		return Location{Dir: filepath.Join(base, Name), Legacy: filepath.Join(base, LegacyName)}, nil
	case "windows":
		if distribution == "msix" {
			// The Store edition keeps a folder outside the package's own app
			// data, which Windows deletes on uninstall and hides from other
			// programs (see docs/windows.md).
			profile := getenv("USERPROFILE")
			if profile == "" {
				return Location{}, errors.New("%USERPROFILE% is not defined")
			}
			return Location{Dir: filepath.Join(profile, "."+Name), Legacy: filepath.Join(profile, "."+LegacyName)}, nil
		}
		local := getenv("LOCALAPPDATA")
		if local == "" {
			return Location{}, errors.New("%LOCALAPPDATA% is not defined")
		}
		l := Location{Dir: filepath.Join(local, Name), Legacy: filepath.Join(local, LegacyName), KeepIn: local}
		if roaming := getenv("APPDATA"); roaming != "" {
			if older := filepath.Join(roaming, LegacyName); !same(older, l.Legacy) && !same(older, l.Dir) {
				// %APPDATA% roams between computers; the kept copy must not.
				l.Legacy2 = older
			}
		}
		return l, nil
	}
	home := getenv("HOME")
	data := getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(data) {
		if home == "" {
			return Location{}, errors.New("neither $XDG_DATA_HOME nor $HOME are defined")
		}
		data = filepath.Join(home, ".local", "share")
	}
	// Earlier versions used os.UserConfigDir, which refuses a relative
	// $XDG_CONFIG_HOME; they kept nothing anywhere then.
	config := getenv("XDG_CONFIG_HOME")
	switch {
	case config == "" && home != "":
		config = filepath.Join(home, ".config")
	case !filepath.IsAbs(config):
		config = ""
	}
	l := Location{Dir: filepath.Join(data, Name), Legacy: filepath.Join(data, LegacyName)}
	if config != "" {
		if older := filepath.Join(config, LegacyName); !same(older, l.Legacy) && !same(older, l.Dir) {
			l.Legacy2 = older
		}
	}
	return l, nil
}

func withLegacy(dir, legacyBase string) Location {
	l := Location{Dir: dir}
	if legacyBase != "" {
		if legacy := filepath.Join(legacyBase, Name); !same(legacy, dir) {
			l.Legacy = legacy
		}
	}
	return l
}

// Names reports whether dir is one of the default folders, new or old. A
// login item or script made by an earlier version names the old one.
func (l Location) Names(dir string) bool {
	if l.Dir != "" && same(dir, l.Dir) {
		return true
	}
	for _, from := range []string{l.Legacy, l.Legacy2} {
		if from != "" && same(dir, from) {
			return true
		}
	}
	return false
}

// InUse is the folder wasync uses now: Dir, unless only the old folder holds
// data, which then stays in use until Move has moved it.
func (l Location) InUse() string {
	if !HoldsData(l.Dir) {
		for _, from := range []string{l.Legacy, l.Legacy2} {
			if from != "" && HoldsData(from) && !moved(from) {
				return from
			}
		}
	}
	return l.Dir
}

// HoldsData reports whether dir exists and holds anything but lock files and
// the record of who holds them.
func HoldsData(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !housekeeping(e.Name()) {
			return true
		}
	}
	return false
}

// housekeeping names the files in the data folder that are not data: lock
// files, which wasync makes again whenever it needs them, the record of
// which process holds one, and files the file manager leaves.
func housekeeping(name string) bool {
	name = strings.ToLower(name)
	switch name {
	case processlock.OwnerFile, ".ds_store", "desktop.ini", "thumbs.db":
		return true
	}
	return strings.HasSuffix(name, ".lock")
}

// moved reports whether the data was moved out of dir.
func moved(dir string) bool {
	_, err := os.Lstat(filepath.Join(dir, NoteFile))
	return err == nil
}

func same(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}
