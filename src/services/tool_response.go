package services

import (
	"encoding/json"
	"strings"
)

// finalResponseText returns a CLI's final response text from structured JSON
// output, leaving plain output untouched. Claude's stream-json emits assistant
// events followed by a result event; Droid's json format emits a JSON result
// object. The raw stream is never rewritten here, so logs keep what the tool
// actually printed.
func finalResponseText(output string) string {
	var acc responseAccumulator
	lines := strings.Split(output, "\n")
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !startsJSONValue(trimmed) {
			continue
		}
		var value any
		if json.Unmarshal([]byte(trimmed), &value) == nil {
			acc.add(value)
		}
	}
	if acc.result == "" {
		acc.addMultilineJSON(lines)
	}
	if text := acc.text(); text != "" {
		return text
	}
	return output
}

type responseAccumulator struct {
	result    string
	assistant string
}

func (a *responseAccumulator) text() string {
	if a.result != "" {
		return a.result
	}
	return a.assistant
}

func (a *responseAccumulator) add(value any) {
	switch v := value.(type) {
	case []any:
		for _, item := range v {
			a.add(item)
		}
	case map[string]any:
		a.addObject(v)
	}
}

func (a *responseAccumulator) addObject(event map[string]any) {
	typ, _ := event["type"].(string)
	role, _ := event["role"].(string)
	if typ == "assistant" || role == "assistant" {
		if text := assistantEventText(event); text != "" {
			a.assistant = text
		}
		return
	}
	if typ == "system" || typ == "user" || role == "user" {
		return
	}
	if text := responseEventText(event); text != "" {
		a.result = text
	}
	for _, key := range []string{"events", "messages"} {
		if nested, ok := event[key]; ok {
			a.add(nested)
		}
	}
}

func responseEventText(event map[string]any) string {
	typ, _ := event["type"].(string)
	if typ == "result" {
		return firstResponseValue(event, "result", "output", "response")
	}
	return firstResponseValue(event, "result", "output", "response", "finalResponse", "final_response")
}

func firstResponseValue(event map[string]any, keys ...string) string {
	for _, key := range keys {
		if value, ok := event[key]; ok {
			if text := responseValueText(value); text != "" {
				return text
			}
		}
	}
	return ""
}

func responseValueText(value any) string {
	switch v := value.(type) {
	case string:
		return v
	case []any:
		return contentBlocksText(v)
	case map[string]any:
		for _, key := range []string{"text", "content", "message", "result"} {
			if nested, ok := v[key]; ok {
				if text := responseValueText(nested); text != "" {
					return text
				}
			}
		}
	}
	return ""
}

func assistantEventText(event map[string]any) string {
	if message, ok := event["message"].(map[string]any); ok {
		if text := responseValueText(message["content"]); text != "" {
			return text
		}
		if text, ok := message["text"].(string); ok {
			return text
		}
	}
	if text := responseValueText(event["content"]); text != "" {
		return text
	}
	text, _ := event["text"].(string)
	return text
}

func contentBlocksText(items []any) string {
	var parts []string
	for _, item := range items {
		block, ok := item.(map[string]any)
		if !ok {
			if text, ok := item.(string); ok && text != "" {
				parts = append(parts, text)
			}
			continue
		}
		typ, _ := block["type"].(string)
		if typ == "tool_use" || typ == "tool_result" || typ == "thinking" {
			continue
		}
		if text, ok := block["text"].(string); ok && text != "" {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, "\n")
}

func (a *responseAccumulator) addMultilineJSON(lines []string) {
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !startsJSONValue(trimmed) {
			continue
		}
		var compact any
		if json.Unmarshal([]byte(trimmed), &compact) == nil {
			continue
		}
		dec := json.NewDecoder(strings.NewReader(strings.Join(lines[i:], "\n")))
		for {
			var value any
			if err := dec.Decode(&value); err != nil {
				break
			}
			a.add(value)
			if a.result != "" {
				return
			}
		}
	}
}

func startsJSONValue(trimmed string) bool {
	return strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[")
}
