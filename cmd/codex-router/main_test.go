package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"codex-router/internal/config"
	"codex-router/internal/intelligence"
	"codex-router/internal/routing"
)

// The router launches the test binary as a synthetic Codex App Server.
func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == "app-server" {
		os.Exit(serveFixture())
	}
	os.Exit(m.Run())
}

func serveFixture() int {
	reader := json.NewDecoder(os.Stdin)
	writer := json.NewEncoder(os.Stdout)
	var request struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
	}
	if reader.Decode(&request) != nil || request.Method != "model/list" {
		return 1
	}
	if err := writer.Encode(map[string]any{
		"id":     request.ID,
		"result": json.RawMessage(`{"data":[{"model":"fixture","supportedReasoningEfforts":[{"reasoningEffort":"high"}]}]}`),
	}); err != nil {
		return 1
	}
	var turn json.RawMessage
	if reader.Decode(&turn) != nil || writer.Encode(turn) != nil {
		return 1
	}
	return 37
}

func buildRouter(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "codex-router")
	if runtime.GOOS == "windows" {
		path += ".exe"
	}
	cmd := exec.Command("go", "build", "-trimpath", "-o", path, ".")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build router: %v\n%s", err, output)
	}
	return path
}

func TestExecutable(t *testing.T) {
	router := buildRouter(t)
	fixture, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{
		ClientPaths:  config.ClientPaths{CodexExecutable: fixture},
		Routes:       map[string]routing.Route{"#test": {Model: "fixture", Effort: "high"}},
		Intelligence: config.Intelligence{Mode: "off"},
	}
	data, err := cfg.JSON()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), config.FileName)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_ROUTER_CONFIG", path)

	run := func(t *testing.T, input string, exit int, args ...string) []byte {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, router, args...)
		cmd.Stdin = strings.NewReader(input)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		cmd.WaitDelay = 2 * time.Second
		err := cmd.Run()
		if ctx.Err() != nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != exit || exit == 0 && err != nil {
			t.Fatalf("%v: expected exit %d, got %v (%v): %s", args, exit, cmd.ProcessState, err, stderr.String())
		}
		return stdout.Bytes()
	}

	t.Run("help", func(t *testing.T) {
		if !bytes.Contains(run(t, "", 0, "--help"), []byte("--status --json")) {
			t.Fatal("missing status command")
		}
	})
	t.Run("status", func(t *testing.T) {
		var status intelligence.Snapshot
		if err := json.Unmarshal(run(t, "", 0, "--status", "--json"), &status); err != nil {
			t.Fatal(err)
		}
		if status.Mode != "off" || !status.Fallback {
			t.Fatal("expected native fallback")
		}
	})
	t.Run("invalid arguments", func(t *testing.T) {
		if len(run(t, "", 1, "--status", "--invalid")) != 0 {
			t.Fatal("error output reached stdout")
		}
	})
	t.Run("routed turn", func(t *testing.T) {
		input := `{"id":1,"method":"turn/start","params":{"threadId":"example","input":[{"type":"text","text":"#test Check this."}]}}` + "\n"
		output := run(t, input, 37, "app-server")
		var turn struct {
			ID     int
			Params struct {
				ThreadID string
				Model    string
				Effort   string
				Input    []struct{ Text string }
			}
		}
		if err := json.Unmarshal(output, &turn); err != nil {
			t.Fatal(err)
		}
		p := turn.Params
		if turn.ID != 1 || p.ThreadID != "example" || p.Model != "fixture" || p.Effort != "high" ||
			len(p.Input) != 1 || p.Input[0].Text != "Check this." {
			t.Fatalf("unexpected forwarded turn: %s", output)
		}
	})
}
