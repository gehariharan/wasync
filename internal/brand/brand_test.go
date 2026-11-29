package brand

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestBrandJSONMatchesTheConstants(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot find this test's file")
	}
	b, err := os.ReadFile(filepath.Join(filepath.Dir(file), "..", "..", "brand.json"))
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		DisplayName string `json:"displayName"`
		Command     string `json:"command"`
		AxiCommand  string `json:"axiCommand"`
		DataDir     string `json:"dataDir"`
		SitePath    string `json:"sitePath"`
		AssetPrefix string `json:"assetPrefix"`
	}
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if got.DisplayName != DisplayName || got.Command != Command || got.AxiCommand != AxiCommand ||
		got.DataDir != DataDir || got.SitePath != SitePath || got.AssetPrefix != AssetPrefix {
		t.Fatalf("brand.json %+v does not match the constants; change them together", got)
	}
}
