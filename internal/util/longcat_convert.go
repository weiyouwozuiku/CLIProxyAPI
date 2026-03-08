// Package util provides utility functions for the CLI Proxy API.
// This file implements conversion of Meituan longcat model's custom XML-like
// tool call format into the standard OpenAI tool_calls JSON format.
package util

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync/atomic"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// longcatToolCallStart is the opening tag for a longcat tool call block.
const longcatToolCallStart = "<longcat_tool_call>"

// longcatToolCallEnd is the closing tag for a longcat tool call block.
const longcatToolCallEnd = "</longcat_tool_call>"

// longcatArgKeyTag matches <longcat_arg_key>...</longcat_arg_key>.
var longcatArgKeyRe = regexp.MustCompile(`<longcat_arg_key>([\s\S]*?)</longcat_arg_key>`)

// longcatArgValueRe matches <longcat_arg_value>...</longcat_arg_value>.
var longcatArgValueRe = regexp.MustCompile(`<longcat_arg_value>([\s\S]*?)</longcat_arg_value>`)

// longcatBlockRe matches a complete <longcat_tool_call>...</longcat_tool_call> block.
var longcatBlockRe = regexp.MustCompile(`(?s)<longcat_tool_call>([\s\S]*?)</longcat_tool_call>`)

// callIDCounter provides monotonically increasing IDs for generated tool call IDs.
var callIDCounter atomic.Int64

// cloneBytes returns an independent copy of b.
func cloneBytes(b []byte) []byte {
	if b == nil {
		return nil
	}
	c := make([]byte, len(b))
	copy(c, b)
	return c
}

// ContainsLongcatToolCall returns true if data contains a longcat tool call tag.
func ContainsLongcatToolCall(data []byte) bool {
	return strings.Contains(string(data), longcatToolCallStart)
}

// ContainsLongcatToolCallEnd returns true if data contains a longcat tool call closing tag.
func ContainsLongcatToolCallEnd(data []byte) bool {
	return strings.Contains(string(data), longcatToolCallEnd)
}

// LongcatToolCall represents a parsed longcat tool call converted to OpenAI format.
type LongcatToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

// ParseLongcatToolCalls parses all <longcat_tool_call> blocks from content,
// returning structured tool calls and the content with all tool call blocks removed.
func ParseLongcatToolCalls(content string) ([]LongcatToolCall, string) {
	matches := longcatBlockRe.FindAllStringSubmatchIndex(content, -1)
	if len(matches) == 0 {
		return nil, content
	}

	var toolCalls []LongcatToolCall
	cleaned := content

	// Process matches in reverse order so indices remain valid when we remove blocks.
	for i := len(matches) - 1; i >= 0; i-- {
		m := matches[i]
		fullStart, fullEnd := m[0], m[1]
		innerStart, innerEnd := m[2], m[3]
		inner := content[innerStart:innerEnd]

		tc := parseSingleToolCall(inner)
		toolCalls = append([]LongcatToolCall{tc}, toolCalls...)

		// Remove the entire block from cleaned content
		cleaned = cleaned[:fullStart] + cleaned[fullEnd:]
	}

	// Trim leading/trailing whitespace left by removal
	cleaned = strings.TrimSpace(cleaned)

	return toolCalls, cleaned
}

// parseSingleToolCall parses the inner content of one <longcat_tool_call> block.
// The inner content has the format:
//
//	function_name
//	<longcat_arg_key>key1</longcat_arg_key>
//	<longcat_arg_value>value1</longcat_arg_value>
//	<longcat_arg_key>key2</longcat_arg_key>
//	<longcat_arg_value>value2</longcat_arg_value>
func parseSingleToolCall(inner string) LongcatToolCall {
	// Extract function name: the first non-empty line before any <longcat_arg_key>
	funcName := extractFunctionName(inner)

	// Extract key-value argument pairs
	keys := longcatArgKeyRe.FindAllStringSubmatch(inner, -1)
	values := longcatArgValueRe.FindAllStringSubmatch(inner, -1)

	// Use map[string]any to support different types (strings, arrays, objects)
	args := make(map[string]any)
	for i := 0; i < len(keys) && i < len(values); i++ {
		key := strings.TrimSpace(keys[i][1])
		value := strings.TrimSpace(values[i][1])
		if key != "" {
			// Try to parse value as JSON to handle arrays and objects
			// If it's not valid JSON, treat it as a string
			var parsedValue any
			if err := json.Unmarshal([]byte(value), &parsedValue); err == nil {
				args[key] = parsedValue
			} else {
				// Keep as string if not valid JSON
				args[key] = value
			}
		}
	}

	argsJSON, _ := json.Marshal(args)

	id := fmt.Sprintf("call_longcat_%d", callIDCounter.Add(1))

	tc := LongcatToolCall{
		ID:   id,
		Type: "function",
	}
	tc.Function.Name = funcName
	tc.Function.Arguments = string(argsJSON)
	return tc
}

// extractFunctionName extracts the function name from the inner content of a tool call block.
// The function name is the first non-empty text before any <longcat_arg_key> tag.
func extractFunctionName(inner string) string {
	// Find position of first <longcat_arg_key>
	idx := strings.Index(inner, "<longcat_arg_key>")
	var nameSection string
	if idx >= 0 {
		nameSection = inner[:idx]
	} else {
		nameSection = inner
	}

	// The function name is the trimmed content
	name := strings.TrimSpace(nameSection)

	// If multi-line, take the first non-empty line
	lines := strings.Split(name, "\n")
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" {
			return trimmed
		}
	}
	return name
}

// ConvertLongcatResponse converts a non-streaming OpenAI-format response JSON
// that may contain longcat tool call tags in the content (or reasoning_content
// for thinking models) into standard OpenAI format with proper tool_calls array.
func ConvertLongcatResponse(rawJSON []byte) []byte {
	// Check all choices for longcat tool calls in message content or reasoning_content
	choices := gjson.GetBytes(rawJSON, "choices")
	if !choices.Exists() || !choices.IsArray() {
		return rawJSON
	}

	result := rawJSON
	choices.ForEach(func(key, choice gjson.Result) bool {
		idx := key.Int()
		basePath := fmt.Sprintf("choices.%d.message", idx)

		// Try content field first
		content := choice.Get("message.content")
		if content.Exists() && content.Type == gjson.String {
			contentStr := content.String()
			if strings.Contains(contentStr, longcatToolCallStart) {
				toolCalls, cleanedContent := ParseLongcatToolCalls(contentStr)
				if len(toolCalls) > 0 {
					result, _ = sjson.SetBytes(result, basePath+".content", cleanedContent)
					result, _ = sjson.SetBytes(result, basePath+".tool_calls", toolCalls)
					result, _ = sjson.SetBytes(result, fmt.Sprintf("choices.%d.finish_reason", idx), "tool_calls")
					return true
				}
			}
		}

		// Fallback: check reasoning_content for thinking models that embed
		// tool call XML in the reasoning output instead of content.
		reasoning := choice.Get("message.reasoning_content")
		if reasoning.Exists() && reasoning.Type == gjson.String {
			reasoningStr := reasoning.String()
			if strings.Contains(reasoningStr, longcatToolCallStart) {
				toolCalls, cleanedReasoning := ParseLongcatToolCalls(reasoningStr)
				if len(toolCalls) > 0 {
					result, _ = sjson.SetBytes(result, basePath+".reasoning_content", cleanedReasoning)
					result, _ = sjson.SetBytes(result, basePath+".tool_calls", toolCalls)
					// Ensure content field exists so clients see a valid assistant message
					if !content.Exists() || content.Type == gjson.Null {
						result, _ = sjson.SetBytes(result, basePath+".content", "")
					}
					result, _ = sjson.SetBytes(result, fmt.Sprintf("choices.%d.finish_reason", idx), "tool_calls")
				}
			}
		}

		return true
	})

	return result
}

// ConvertLongcatStreamChunk converts a single SSE streaming chunk that may contain
// longcat tool call tags in delta.content (or delta.reasoning_content for thinking
// models) into standard OpenAI format.
// This is for chunks where the complete tool call is contained in a single chunk.
func ConvertLongcatStreamChunk(rawJSON []byte) []byte {
	choices := gjson.GetBytes(rawJSON, "choices")
	if !choices.Exists() || !choices.IsArray() {
		return rawJSON
	}

	result := rawJSON
	choices.ForEach(func(key, choice gjson.Result) bool {
		idx := key.Int()
		basePath := fmt.Sprintf("choices.%d.delta", idx)

		// Try content field first
		content := choice.Get("delta.content")
		if content.Exists() && content.Type == gjson.String {
			contentStr := content.String()
			if strings.Contains(contentStr, longcatToolCallStart) && strings.Contains(contentStr, longcatToolCallEnd) {
				toolCalls, cleanedContent := ParseLongcatToolCalls(contentStr)
				if len(toolCalls) > 0 {
					if cleanedContent == "" {
						result, _ = sjson.DeleteBytes(result, basePath+".content")
					} else {
						result, _ = sjson.SetBytes(result, basePath+".content", cleanedContent)
					}
					result, _ = sjson.SetBytes(result, basePath+".tool_calls", toolCalls)
					result, _ = sjson.SetBytes(result, fmt.Sprintf("choices.%d.finish_reason", idx), "tool_calls")
					return true
				}
			}
		}

		// Fallback: check reasoning_content for thinking models
		reasoning := choice.Get("delta.reasoning_content")
		if reasoning.Exists() && reasoning.Type == gjson.String {
			reasoningStr := reasoning.String()
			if strings.Contains(reasoningStr, longcatToolCallStart) && strings.Contains(reasoningStr, longcatToolCallEnd) {
				toolCalls, cleanedReasoning := ParseLongcatToolCalls(reasoningStr)
				if len(toolCalls) > 0 {
					if cleanedReasoning == "" {
						result, _ = sjson.DeleteBytes(result, basePath+".reasoning_content")
					} else {
						result, _ = sjson.SetBytes(result, basePath+".reasoning_content", cleanedReasoning)
					}
					result, _ = sjson.SetBytes(result, basePath+".tool_calls", toolCalls)
					result, _ = sjson.SetBytes(result, fmt.Sprintf("choices.%d.finish_reason", idx), "tool_calls")
				}
			}
		}

		return true
	})

	return result
}

// LongcatStreamAccumulator accumulates streaming content to detect and convert
// longcat tool call tags that may span multiple SSE chunks.
type LongcatStreamAccumulator struct {
	// accumulating indicates we are in the middle of accumulating a tool call block
	accumulating bool
	// reasoningMode is true when accumulating from reasoning_content instead of content
	reasoningMode bool
	// accumulated content within a tool call block (between start and end tags)
	buffer strings.Builder
	// prefix content before the tool call block in the current accumulation
	prefixContent string
	// lastChunkTemplate stores the JSON template from the chunk that started accumulation
	// (used to reconstruct the output chunk with tool calls)
	lastChunkTemplate []byte
}

// NewLongcatStreamAccumulator creates a new stream accumulator.
func NewLongcatStreamAccumulator() *LongcatStreamAccumulator {
	return &LongcatStreamAccumulator{}
}

// ProcessChunk processes a single SSE line (starting with "data: ") and returns
// zero or more output lines. It may buffer content internally when a tool call
// tag spans multiple chunks.
//
// Returns:
//   - lines: processed SSE data lines to emit (without "data: " prefix)
//   - Each line is a complete JSON chunk ready to be prefixed with "data: "
func (a *LongcatStreamAccumulator) ProcessChunk(jsonData []byte) [][]byte {
	// Determine which field contains the text: try content first, then reasoning_content
	contentField := "choices.0.delta.content"
	isReasoning := false
	content := gjson.GetBytes(jsonData, contentField)
	if !content.Exists() || content.Type != gjson.String {
		contentField = "choices.0.delta.reasoning_content"
		content = gjson.GetBytes(jsonData, contentField)
		isReasoning = true
	}
	if !content.Exists() || content.Type != gjson.String {
		if !a.accumulating {
			return [][]byte{cloneBytes(jsonData)}
		}
		// While accumulating, pass through non-content chunks (like usage)
		return [][]byte{cloneBytes(jsonData)}
	}

	contentStr := content.String()

	// Case 1: Not accumulating and no tool call tag → passthrough
	if !a.accumulating && !strings.Contains(contentStr, longcatToolCallStart) {
		return [][]byte{cloneBytes(jsonData)}
	}

	// Case 2: Not accumulating but found start tag → begin accumulation
	if !a.accumulating && strings.Contains(contentStr, longcatToolCallStart) {
		// Check if we also have end tag (complete in one chunk)
		if strings.Contains(contentStr, longcatToolCallEnd) {
			// Complete tool call in a single chunk
			return [][]byte{ConvertLongcatStreamChunk(jsonData)}
		}

		// Start accumulating
		a.accumulating = true
		a.reasoningMode = isReasoning
		a.buffer.Reset()

		// Split content at the start tag
		idx := strings.Index(contentStr, longcatToolCallStart)
		a.prefixContent = contentStr[:idx]
		a.buffer.WriteString(contentStr[idx:])
		a.lastChunkTemplate = cloneBytes(jsonData)

		// If there's prefix content, emit it immediately
		if strings.TrimSpace(a.prefixContent) != "" {
			prefixChunk, _ := sjson.SetBytes(jsonData, contentField, a.prefixContent)
			return [][]byte{prefixChunk}
		}

		return nil // Buffer, don't emit yet
	}

	// Case 3: Currently accumulating
	if a.accumulating {
		a.buffer.WriteString(contentStr)

		// Check if we now have a complete tool call block
		accumulated := a.buffer.String()
		if strings.Contains(accumulated, longcatToolCallEnd) {
			a.accumulating = false

			// Determine which field to write based on how accumulation started
			field := "choices.0.delta.content"
			if a.reasoningMode {
				field = "choices.0.delta.reasoning_content"
			}

			// Parse the accumulated content
			toolCalls, cleanedContent := ParseLongcatToolCalls(accumulated)
			if len(toolCalls) == 0 {
				// False alarm, emit accumulated content as-is
				out, _ := sjson.SetBytes(a.lastChunkTemplate, field, accumulated)
				return [][]byte{out}
			}

			// Build the tool call chunk
			out := a.lastChunkTemplate
			if cleanedContent == "" {
				out, _ = sjson.DeleteBytes(out, field)
			} else {
				out, _ = sjson.SetBytes(out, field, cleanedContent)
			}
			out, _ = sjson.SetBytes(out, "choices.0.delta.tool_calls", toolCalls)
			out, _ = sjson.SetBytes(out, "choices.0.finish_reason", "tool_calls")

			// Check if there's content after the last </longcat_tool_call>
			lastEnd := strings.LastIndex(accumulated, longcatToolCallEnd)
			afterContent := strings.TrimSpace(accumulated[lastEnd+len(longcatToolCallEnd):])

			var result [][]byte
			result = append(result, out)

			if afterContent != "" {
				// Check for another tool call start
				if strings.Contains(afterContent, longcatToolCallStart) {
					// More tool calls to accumulate
					a.accumulating = true
					a.buffer.Reset()
					idx := strings.Index(afterContent, longcatToolCallStart)
					prefix := afterContent[:idx]
					a.buffer.WriteString(afterContent[idx:])
					if strings.TrimSpace(prefix) != "" {
						afterChunk, _ := sjson.SetBytes(a.lastChunkTemplate, field, prefix)
						result = append(result, afterChunk)
					}
				} else {
					afterChunk, _ := sjson.SetBytes(a.lastChunkTemplate, field, afterContent)
					result = append(result, afterChunk)
				}
			}

			return result
		}

		// Still accumulating, don't emit
		return nil
	}

	return [][]byte{cloneBytes(jsonData)}
}
