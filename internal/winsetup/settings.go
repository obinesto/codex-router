package winsetup

import (
	"bytes"
	"encoding/json"
	"errors"
)

const executableSetting = "chatgpt.cliExecutable"

type setting struct {
	value             json.RawMessage
	start, end, comma int
	insert            int
	hasMembers        bool
}

// inspectSetting accepts VS Code's JSON with comments and trailing commas.
// Masking those bytes keeps offsets into the original file intact.
func inspectSetting(data []byte) (setting, error) {
	syntax := bytes.Clone(data)
	if bytes.HasPrefix(syntax, []byte{0xef, 0xbb, 0xbf}) {
		copy(syntax, "   ")
	}
	for i := 0; i < len(syntax); i++ {
		switch syntax[i] {
		case '"':
			for i++; i < len(syntax) && syntax[i] != '"'; i++ {
				if syntax[i] == '\\' {
					i++
				}
			}
		case '/':
			if i+1 >= len(syntax) {
				break
			}
			switch syntax[i+1] {
			case '/':
				for ; i < len(syntax) && syntax[i] != '\r' && syntax[i] != '\n'; i++ {
					syntax[i] = ' '
				}
			case '*':
				end := bytes.Index(syntax[i+2:], []byte("*/"))
				if end < 0 {
					return setting{}, errors.New("unterminated comment in VS Code settings")
				}
				end += i + 4
				for ; i < end; i++ {
					if syntax[i] != '\r' && syntax[i] != '\n' {
						syntax[i] = ' '
					}
				}
				i--
			}
		}
	}
	strict := bytes.Clone(syntax)
	for i := 0; i < len(strict); i++ {
		switch strict[i] {
		case '"':
			for i++; i < len(strict) && strict[i] != '"'; i++ {
				if strict[i] == '\\' {
					i++
				}
			}
		case ',':
			before := bytes.TrimRight(syntax[:i], " \t\r\n")
			next := skipSpace(syntax, i+1)
			if len(before) != 0 && !bytes.ContainsRune([]byte("{[,:"), rune(before[len(before)-1])) &&
				next < len(strict) && (strict[next] == '}' || strict[next] == ']') {
				strict[i] = ' '
			}
		}
	}
	if !json.Valid(strict) {
		return setting{}, errors.New("VS Code settings contain invalid JSON")
	}
	decoder := json.NewDecoder(bytes.NewReader(strict))
	token, _ := decoder.Token()
	if token != json.Delim('{') {
		return setting{}, errors.New("VS Code settings must be a JSON object")
	}
	result := setting{comma: -1, insert: int(decoder.InputOffset())}
	previousEnd := result.insert
	for decoder.More() {
		start := skipSpace(syntax, previousEnd)
		commaBefore := -1
		if syntax[start] == ',' {
			commaBefore = start
			start = skipSpace(syntax, start+1)
		}
		key, _ := decoder.Token()
		valueStart := skipSpace(syntax, int(decoder.InputOffset()))
		valueStart = skipSpace(syntax, valueStart+1) // skip the colon
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return setting{}, errors.New("cannot read VS Code setting")
		}
		end := int(decoder.InputOffset())
		if key == executableSetting {
			if result.value != nil {
				return setting{}, errors.New("VS Code settings contain duplicate Codex executable overrides")
			}
			result.value, result.start, result.end = bytes.Clone(data[valueStart:end]), start, end
			result.comma = commaBefore
			if next := skipSpace(syntax, end); syntax[next] == ',' {
				result.comma = next
			}
		}
		previousEnd = end
		result.hasMembers, result.insert = true, end
	}
	return result, nil
}

func skipSpace(data []byte, offset int) int {
	for offset < len(data) && bytes.ContainsRune([]byte(" \t\r\n"), rune(data[offset])) {
		offset++
	}
	return offset
}

func (s setting) replace(data []byte, value json.RawMessage) []byte {
	if s.value != nil {
		if value != nil {
			start := s.end - len(s.value)
			return concat(data[:start], value, data[s.end:])
		}
		if s.comma < 0 {
			return concat(data[:s.start], data[s.end:])
		}
		if s.comma < s.start {
			return concat(data[:s.comma], data[s.comma+1:s.start], data[s.end:])
		}
		return concat(data[:s.start], data[s.end:s.comma], data[s.comma+1:])
	}
	if value == nil {
		return data
	}
	eol := []byte("\n")
	if bytes.Contains(data, []byte("\r\n")) {
		eol = []byte("\r\n")
	}
	var comma []byte
	if s.hasMembers {
		comma = []byte(",")
	}
	return concat(data[:s.insert], comma, eol, []byte("  \""+executableSetting+"\": "), value, eol, data[s.insert:])
}

func concat(parts ...[]byte) []byte {
	return bytes.Join(parts, nil)
}
