package mcp

import (
	"context"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/haflettjm/llm-tutor/internal/app/setup"
	typeconfig "github.com/haflettjm/llm-tutor/internal/types/config"
	"github.com/haflettjm/llm-tutor/internal/types/event"
	"github.com/haflettjm/llm-tutor/internal/types/profile"
	"github.com/haflettjm/llm-tutor/internal/types/progress"
	"github.com/haflettjm/llm-tutor/internal/types/scratchpad"
	"github.com/mark3labs/mcp-go/client"
	protocol "github.com/mark3labs/mcp-go/mcp"
)

func TestSharedMemoryAcrossTransportsAndRestart(t *testing.T) {
	dir := t.TempDir()
	cfg := typeconfig.Config{DataDir: dir}
	if err := setup.Run(cfg); err != nil {
		t.Fatal(err)
	}
	newServer := func() *Server {
		p, err := progress.Load(filepath.Join(dir, "progress.json"))
		if err != nil {
			t.Fatal(err)
		}
		prof, err := profile.Load(filepath.Join(dir, "learner-profile.json"))
		if err != nil {
			t.Fatal(err)
		}
		pad, err := scratchpad.Load(filepath.Join(dir, "scratchpad.json"))
		if err != nil {
			t.Fatal(err)
		}
		return New(cfg, p, prof, pad, event.Open(filepath.Join(dir, "learning-events.jsonl")))
	}
	srv := httptest.NewServer(newServer().Handler())
	defer srv.Close()
	ctx := context.Background()
	httpClient, err := client.NewStreamableHttpClient(srv.URL + "/mcp")
	if err != nil {
		t.Fatal(err)
	}
	sseClient, err := client.NewSSEMCPClient(srv.URL + "/sse")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []*client.Client{httpClient, sseClient} {
		defer c.Close()
		if err := c.Start(ctx); err != nil {
			t.Fatal(err)
		}
		_, err := c.Initialize(ctx, protocol.InitializeRequest{Params: protocol.InitializeParams{ProtocolVersion: protocol.LATEST_PROTOCOL_VERSION, ClientInfo: protocol.Implementation{Name: "test", Version: "1"}}})
		if err != nil {
			t.Fatal(err)
		}
	}
	call := func(c *client.Client, name string, args map[string]any) string {
		t.Helper()
		result, err := c.CallTool(ctx, protocol.CallToolRequest{Params: protocol.CallToolParams{Name: name, Arguments: args}})
		if err != nil {
			t.Fatal(err)
		}
		if result.IsError {
			t.Fatalf("tool %s: %v", name, result.Content)
		}
		if len(result.Content) != 1 {
			t.Fatalf("unexpected content: %v", result.Content)
		}
		text, ok := result.Content[0].(protocol.TextContent)
		if !ok {
			t.Fatalf("unexpected content: %v", result.Content)
		}
		return text.Text
	}
	call(httpClient, "update_learner_identity", map[string]any{"goal": "learn concurrency"})
	call(httpClient, "write_scratchpad", map[string]any{"session_id": "one", "turn": 1, "note": "first agent note"})
	call(sseClient, "write_scratchpad", map[string]any{"session_id": "two", "turn": 1, "note": "second agent note"})
	got := call(sseClient, "get_learner_context", map[string]any{"session_id": "one"})
	if !strings.Contains(got, "learn concurrency") || !strings.Contains(got, "first agent note") || strings.Contains(got, "second agent note") {
		t.Fatal(got)
	}
	call(sseClient, "end_session", map[string]any{"session_id": "two", "note": "completed session"})
	got = call(httpClient, "get_learner_context", map[string]any{"session_id": "one"})
	if !strings.Contains(got, "first agent note") || !strings.Contains(got, "completed session") {
		t.Fatal(got)
	}
	restored := newServer()
	if restored.profile.Get().Goal != "learn concurrency" || len(restored.scratch.Get("one").Notes) != 1 || len(restored.scratch.Get("two").Notes) != 0 {
		t.Fatal("memory did not survive reload or session isolation failed")
	}
}
