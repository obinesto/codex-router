package intelligence

import (
	"bytes"
	"encoding/json"
	"math"
	"regexp"
	"slices"
	"strings"

	"codex-router/internal/config"
	"codex-router/internal/routing"
)

type Task struct {
	Text    string `json:"task"`
	Context string `json:"context"`
}

type payload map[string]any

func encode(v any) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return strings.TrimSuffix(b.String(), "\n")
}

func requestBody(cfg config.Intelligence, provider, model string, task Task) string {
	assessment := cfg.DecisionSettings()
	if provider == config.Groq {
		return groqRequest(model, task, assessment, cfg.GenerationSettings())
	}
	return geminiRequest(model, task, assessment)
}

func groqRequest(model string, task Task, assessment config.Assessment, generation config.Generation) string {
	labels := assessment.Labels()
	schema := payload{"type": "object", "properties": payload{"choice": payload{"type": "string", "enum": labels}}, "required": []string{"choice"}, "additionalProperties": false}
	// Keep the prompt and schema choices in the same order.
	options := make([]string, len(labels))
	for i, label := range labels {
		options[i] = encode(label) + ": " + encode(assessment.Choices[label])
	}
	return encode(payload{
		"model": model, "temperature": generation.Temperature, "reasoning_effort": generation.ReasoningEffort, "include_reasoning": false, "max_completion_tokens": generation.MaxCompletionTokens,
		"messages":        []payload{{"role": "system", "content": assessment.Instructions}, {"role": "user", "content": encode(task) + "\nOptions: {" + strings.Join(options, ", ") + "}"}},
		"response_format": payload{"type": "json_schema", "json_schema": payload{"name": "route", "strict": true, "schema": schema}},
	})
}

func geminiRequest(model string, task Task, assessment config.Assessment) string {
	labels := assessment.Labels()
	criteria := payload{}
	for i, label := range labels {
		criteria[option(i)] = string(label) + ": " + assessment.Choices[label]
	}
	return encode(payload{"model": model, "input": encode(task), "questions": payload{
		"route": payload{"type": "choice", "instructions": assessment.Instructions, "criteria": criteria},
		"procedure": payload{"type": "noul", "instructions": assessment.Procedure.Question, "criteria": payload{
			"true_description":  assessment.Procedure.TrueDescription,
			"false_description": assessment.Procedure.FalseDescription,
		}},
	}})
}

func option(i int) string { return "option" + string(rune('0'+i)) }

type response struct {
	Model   *string `json:"model"`
	Choices []struct {
		Finish  string `json:"finish_reason"`
		Message struct {
			Content string `json:"content"`
			Refusal string `json:"refusal"`
		}
	} `json:"choices"`
	Answers map[string]struct {
		Type          string              `json:"type"`
		Choice        string              `json:"choice"`
		Probabilities map[string]*float64 `json:"probabilities"`
		Yes           *float64            `json:"noul"`
	} `json:"answers"`
	Usage struct {
		Total  int `json:"total_tokens"`
		Input  int `json:"total_input_tokens"`
		Output int `json:"total_output_tokens"`
	} `json:"usage"`
}

func (r response) groq(assessment config.Assessment) routing.Demand {
	if len(r.Choices) != 1 || r.Choices[0].Finish != "stop" {
		return ""
	}
	d := json.NewDecoder(strings.NewReader(r.Choices[0].Message.Content))
	start, err := d.Token()
	if err != nil || start != json.Delim('{') {
		return ""
	}
	key, err := d.Token()
	if err != nil || key != "choice" {
		return ""
	}
	var choice routing.Demand
	if d.Decode(&choice) != nil || !slices.Contains(assessment.Labels(), choice) {
		return ""
	}
	end, err := d.Token()
	if err != nil || end != json.Delim('}') || !json.Valid([]byte(r.Choices[0].Message.Content)) {
		return ""
	}
	return choice
}

func (r response) gemini(task Task, assessment config.Assessment) routing.Demand {
	labels := assessment.Labels()
	procedure := assessment.Procedure
	planning, err := regexp.Compile(procedure.ExcludePattern)
	if err != nil {
		return routing.Unclear
	}
	a := r.Answers["route"]
	if a.Type != "choice" || len(a.Probabilities) != len(labels) {
		return ""
	}
	var demand routing.Demand
	var sum float64
	for i, label := range labels {
		name := option(i)
		p, ok := a.Probabilities[name]
		top := a.Probabilities[a.Choice]
		if !ok || p == nil || top == nil || *p < 0 || *p > 1 || *p > *top {
			return ""
		}
		sum += *p
		if name == a.Choice {
			demand = label
		}
	}
	if !demand.Valid() || math.Abs(sum-1) > 0.05 {
		return ""
	}
	b := r.Answers["procedure"]
	if len(r.Answers) != 2 || b.Type != "noul" || b.Yes == nil || *b.Yes < 0 || *b.Yes > 1 {
		return routing.Unclear
	}
	// The procedure answer must agree with the procedural classification.
	procedural := demand == routing.Focused
	if procedural && (*b.Yes < procedure.Threshold || procedure.ExcludePattern != "" && planning.MatchString(task.Text)) {
		return routing.Unclear
	}
	if !procedural && *b.Yes >= procedure.Threshold {
		return routing.Unclear
	}
	return demand
}
