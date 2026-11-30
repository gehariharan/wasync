package entry

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// Runs the real tool server on real pipes with the real command behind each
// tool, with no wasync anywhere: every reply must be one JSON-RPC line, and the
// commands' own output must come back as tool text rather than leaking into the
// protocol stream.
func TestToolServerOnRealPipesWithNoWasync(t *testing.T) {
	t.Setenv("WASYNC_BIN", "/nonexistent/wasync")
	t.Setenv("WASYNC_AXI_CONFIG_DIR", t.TempDir())
	t.Setenv("WASYNC_API_ADDR", "127.0.0.1:1")
	t.Setenv("WASYNC_AXI_TOKEN", "")

	inR, inW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	oldIn, oldOut := os.Stdin, os.Stdout
	os.Stdin, os.Stdout = inR, outW
	defer func() { os.Stdin, os.Stdout = oldIn, oldOut }()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- serveMCP(ctx) }()

	send := func(line string) { inW.WriteString(line + "\n") }
	send(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`)
	send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	send(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"whatsapp_status","arguments":{}}}`)
	send(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"whatsapp_read_messages","arguments":{"chat":"x"}}}`)
	inW.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	outW.Close()

	var got []map[string]any
	sc := bufio.NewScanner(outR)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		var m map[string]any
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			t.Fatalf("stdout carried something that is not JSON-RPC: %q", sc.Text())
		}
		got = append(got, m)
	}
	if len(got) != 3 {
		t.Fatalf("expected 3 replies, got %d: %v", len(got), got)
	}
	for _, m := range got[1:] {
		res := m["result"].(map[string]any)
		text := res["content"].([]any)[0].(map[string]any)["text"].(string)
		if strings.TrimSpace(text) == "" {
			t.Fatalf("a tool returned no text: %v", m)
		}
	}
}

func TestToolServerReportsUpdateRequired(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1/version" {
			_, _ = w.Write([]byte(`{"request_id":"r-ver","data":{"api_version":1,"api_minor":0,"wasync_version":"0.1.0-preview.20261129192033","schema_version":6,"features":["auth.scopes","chats","chats.match","diagnostics","messages"],"update_required":true,"min_version":"1.0.0"}}`))
			return
		}
		w.WriteHeader(http.StatusUpgradeRequired)
		_, _ = w.Write([]byte(`{"request_id":"r-upd","error_code":"update_required","error":"Watsagent update required: running 0.1.0-preview.20261129192033, minimum supported version is 1.0.0","help":"Ask the user to update Watsagent to 1.0.0 in the Watsagent app"}`))
	}))
	defer srv.Close()

	t.Setenv("WASYNC_BIN", "/nonexistent/wasync")
	t.Setenv("WASYNC_AXI_CONFIG_DIR", t.TempDir())
	t.Setenv("WASYNC_API_ADDR", strings.TrimPrefix(srv.URL, "http://"))
	t.Setenv("WASYNC_AXI_TOKEN", "wsa_test")

	inR, inW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	oldIn, oldOut := os.Stdin, os.Stdout
	os.Stdin, os.Stdout = inR, outW
	defer func() { os.Stdin, os.Stdout = oldIn, oldOut }()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- serveMCP(ctx) }()

	send := func(line string) { _, _ = inW.WriteString(line + "\n") }
	send(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`)
	send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	send(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"whatsapp_list_chats","arguments":{}}}`)
	send(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"whatsapp_status","arguments":{}}}`)
	inW.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	outW.Close()

	var got []map[string]any
	sc := bufio.NewScanner(outR)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		var m map[string]any
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			t.Fatalf("stdout not JSON-RPC: %q", sc.Text())
		}
		got = append(got, m)
	}
	if len(got) != 3 {
		t.Fatalf("expected 3 replies, got %d: %v", len(got), got)
	}
	listRes := got[1]["result"].(map[string]any)
	listText := listRes["content"].([]any)[0].(map[string]any)["text"].(string)
	if isErr, _ := listRes["isError"].(bool); !isErr || !strings.Contains(strings.ToLower(listText), "update required") || !strings.Contains(listText, "update_required") {
		t.Fatalf("whatsapp_list_chats did not report update required: %+v", listRes)
	}
	statusRes := got[2]["result"].(map[string]any)
	statusText := statusRes["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(strings.ToLower(statusText), "update required") {
		t.Fatalf("whatsapp_status did not report update required: %+v", statusRes)
	}
}
