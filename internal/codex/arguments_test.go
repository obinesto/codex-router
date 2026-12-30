package codex

import "testing"

func TestTransport(t *testing.T) {
	tests := []struct {
		args []string
		want bool
	}{
		{[]string{"-c", "features.code_mode_host=true", "-c", "features.windows_sandbox_service=true", "app-server", "--analytics-default-enabled"}, true},
		{[]string{"app-server", "--stdio"}, true},
		{[]string{"app-server", "--listen=stdio://"}, true},
		{[]string{"app-server", "--listen", "stdio://"}, true},
		{[]string{"app-server", "--listen", "ws://127.0.0.1:5151"}, false},
		{[]string{"app-server", "--listen=off"}, false},
		{[]string{"app-server", "--startup-oauth"}, false},
		{[]string{"app-server", "generate-json-schema", "--out", "schemas"}, false},
		{[]string{"app-server", "proxy"}, false},
		{[]string{"--", "app-server"}, false},
		{[]string{"--remote", "unix://"}, false},
		{[]string{"exec", "app-server"}, false},
	}
	for _, test := range tests {
		if got := isStdioServer(test.args); got != test.want {
			t.Errorf("%v: got %v, want %v", test.args, got, test.want)
		}
	}
}

func TestInteractiveArgs(t *testing.T) {
	id := "01a29ec4-24a8-7ca0-9b21-006ecf1988c4"
	for _, test := range []struct {
		args []string
		want bool
	}{
		{nil, true},
		{[]string{"--model", "gpt-6-luna", "Explain the code"}, true},
		{[]string{"resume", "--no-alt-screen", id, "Continue"}, true},
		{[]string{"--", "exec"}, true},
		{[]string{"resume", "--last"}, false},
		{[]string{"-m"}, false},
		{[]string{"--help"}, false},
		{[]string{"--version"}, false},
		{[]string{"--remote=unix://other"}, false},
		{[]string{"app-server", "--analytics-default-enabled"}, false},
		{[]string{"exec", "do work"}, false},
		{[]string{"--profile", "work"}, false},
	} {
		if got := interactiveArgs(test.args); got != test.want {
			t.Errorf("interactiveArgs(%q) = %t, want %t", test.args, got, test.want)
		}
	}
}
