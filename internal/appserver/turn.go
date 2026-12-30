package appserver

import (
	"encoding/json"
	"errors"
	"slices"
)

type clientTurn struct {
	message, params, textItem object
	input                     []json.RawMessage
	index                     int
	text                      string
}

func readTurn(line []byte) clientTurn {
	var turn clientTurn
	if json.Unmarshal(line, &turn.message) != nil ||
		json.Unmarshal(turn.message["params"], &turn.params) != nil ||
		json.Unmarshal(turn.params["input"], &turn.input) != nil {
		return turn
	}
	for index, raw := range turn.input {
		var item object
		if json.Unmarshal(raw, &item) != nil || stringValue(item["type"]) != "text" {
			continue
		}
		turn.index, turn.textItem, turn.text = index, item, stringValue(item["text"])
		break
	}
	return turn
}

func (t *clientTurn) apply(selection route, text string) error {
	if err := t.replaceText(text); err != nil {
		return err
	}
	return t.applyRoute(selection)
}

func (t *clientTurn) replaceText(text string) error {
	if text == t.text {
		return nil
	}
	if err := shiftTextElements(t.textItem, len(t.text)-len(text), len(t.text)); err != nil {
		return err
	}
	if text == "" {
		t.input = slices.Delete(t.input, t.index, t.index+1)
	} else {
		t.textItem["text"] = rawJSON(text)
		t.input[t.index] = rawJSON(t.textItem)
	}
	t.params["input"] = rawJSON(t.input)
	t.message["params"] = rawJSON(t.params)
	return nil
}

// collaborationSettings distinguishes an absent mode from one that cannot be updated safely.
func (t clientTurn) collaborationSettings() (object, object, error) {
	raw := t.params["collaborationMode"]
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil, nil
	}
	var mode, settings object
	if json.Unmarshal(raw, &mode) != nil ||
		json.Unmarshal(mode["settings"], &settings) != nil || settings == nil {
		return nil, nil, errors.New("unsupported collaboration mode settings")
	}
	return mode, settings, nil
}

func (t *clientTurn) applyRoute(selection route) error {
	// Update both representations while preserving the mode and its instructions.
	mode, settings, err := t.collaborationSettings()
	if err != nil {
		return err
	}
	if mode != nil {
		settings["model"] = rawJSON(selection.Model)
		settings["reasoning_effort"] = rawJSON(selection.Effort)
		mode["settings"] = rawJSON(settings)
		t.params["collaborationMode"] = rawJSON(mode)
	}
	t.params["model"] = rawJSON(selection.Model)
	t.params["effort"] = rawJSON(selection.Effort)
	t.message["params"] = rawJSON(t.params)
	return nil
}

func shiftTextElements(item object, removed, length int) error {
	raw, present := item["text_elements"]
	if !present {
		return nil
	}
	var elements []object
	if json.Unmarshal(raw, &elements) != nil {
		return errors.New("invalid structured text elements")
	}
	if len(elements) == 0 {
		return nil
	}
	for _, element := range elements {
		var fields object
		var start, end *int
		if json.Unmarshal(element["byteRange"], &fields) != nil ||
			json.Unmarshal(fields["start"], &start) != nil ||
			json.Unmarshal(fields["end"], &end) != nil || start == nil || end == nil ||
			*start < removed || *end < *start || *end > length {
			return errors.New("directive overlaps or invalidates a structured text element; put the directive before the element")
		}
		fields["start"], fields["end"] = rawJSON(*start-removed), rawJSON(*end-removed)
		element["byteRange"] = rawJSON(fields)
	}
	item["text_elements"] = rawJSON(elements)
	return nil
}
