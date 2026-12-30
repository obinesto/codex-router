package appserver

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestChildExitAndOutput(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "output.txt")
	out, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	in, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	cmd := exec.Command(self, "-test.run=^TestChildHelper$")
	cmd.Env = append(os.Environ(), "CODEX_ROUTER_CHILD_TEST=1")
	cmd.Dir, cmd.Stdin, cmd.Stdout, cmd.Stderr = dir, in, out, os.Stderr
	code, err := Relay(cmd, Options{ShutdownGrace: 45 * time.Second})
	if err != nil || code != 37 {
		t.Fatalf("child exit: code %d, error %v", code, err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "final frame without newline" {
		t.Fatalf("lost child output: %q", got)
	}
}

func TestRelayStopsChildAfterProtocolDisconnect(t *testing.T) {
	for _, mode := range []string{"ignore-eof", "close-stdout"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			self, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			input, client, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer input.Close()
			defer client.Close()
			if mode == "ignore-eof" {
				_ = client.Close()
			}
			cmd := exec.Command(self, "-test.run=^TestChildHelper$")
			cmd.Env = append(os.Environ(), "CODEX_ROUTER_CHILD_TEST="+mode)
			cmd.Stdin, cmd.Stdout, cmd.Stderr = input, io.Discard, os.Stderr
			code, err := Relay(cmd, Options{ShutdownGrace: 2 * time.Second})
			if code != 1 || err == nil || !strings.Contains(err.Error(), "did not exit after its protocol stream closed") {
				t.Fatalf("unexpected shutdown result: exit %d, error %v", code, err)
			}
			if cmd.ProcessState == nil {
				t.Fatal("router returned before waiting for the child")
			}
		})
	}
}

func TestChildHelper(t *testing.T) {
	switch os.Getenv("CODEX_ROUTER_CHILD_TEST") {
	case "ignore-eof":
		time.Sleep(30 * time.Second)
		os.Exit(38)
	case "close-stdout":
		_ = os.Stdout.Close()
		time.Sleep(30 * time.Second)
		os.Exit(38)
	case "1":
	default:
		return
	}
	if _, err := os.Stat("output.txt"); err != nil {
		os.Exit(36)
	}
	_, _ = io.WriteString(os.Stdout, "final frame without newline")
	os.Exit(37)
}
