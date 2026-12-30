package winsetup

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestPatchVSCodeSettings(t *testing.T) {
	const original = "{\r\n" +
		"  // Keep the URL and its comment\r\n" +
		"  \"service\": { \"url\": \"https://example.test/path\", },\r\n" +
		"  \"chatgpt.cliExecutable\": /* retained */ null,\r\n" +
		"}\r\n"
	data := append([]byte{0xef, 0xbb, 0xbf}, []byte(original)...)
	initial, err := inspectSetting(data)
	if err != nil || string(initial.value) != "null" {
		t.Fatalf("parse existing override: %v", err)
	}
	target := json.RawMessage(`"C:\\Program Files\\Codex Router\\codex-router.exe"`)
	updated := initial.replace(data, target)
	expected := bytes.Replace(data, []byte("null"), target, 1)
	if !bytes.Equal(updated, expected) {
		t.Fatalf("unrelated settings or trivia changed: %s", updated)
	}
	current, err := inspectSetting(updated)
	if err != nil || !bytes.Equal(current.replace(updated, initial.value), data) {
		t.Fatalf("restoring prior setting: %v", err)
	}
}

func TestInsertAndRemoveVSCodeSetting(t *testing.T) {
	for _, text := range []string{
		"{}\n",
		"{ // keep\n}\n",
		"{ \"unrelated\": [1, 2,], // keep\n}\n",
		"{ \"unrelated\": 1 /* keep */ }\n",
	} {
		data := []byte(text)
		before, err := inspectSetting(data)
		if err != nil {
			t.Fatal(err)
		}
		target := json.RawMessage(`"router.exe"`)
		updated := before.replace(data, target)
		after, err := inspectSetting(updated)
		if err != nil || !bytes.Equal(after.value, target) {
			t.Fatalf("insert override for %q: %s, %v", text, updated, err)
		}
		restored := after.replace(updated, nil)
		end, err := inspectSetting(restored)
		if err != nil || end.value != nil || (bytes.Contains(data, []byte("keep")) && !bytes.Contains(restored, []byte("keep"))) {
			t.Fatalf("remove override for %q: %s, %v", text, restored, err)
		}
	}
}

func TestRejectAmbiguousVSCodeSettings(t *testing.T) {
	for _, text := range []string{
		`{"chatgpt.cliExecutable":null,"chatgpt.cliExecutable":"old.exe"}`,
		`{"chatgpt.cliExecutable": /*`,
		`[{"chatgpt.cliExecutable": null}]`,
	} {
		if _, err := inspectSetting([]byte(text)); err == nil {
			t.Fatalf("accepted invalid or ambiguous settings: %s", text)
		}
	}
}
