package util

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
)

func TestParseLongcatToolCalls_SingleCall(t *testing.T) {
	content := `<longcat_tool_call>execute_command
<longcat_arg_key>command</longcat_arg_key>
<longcat_arg_value>git log --oneline -5</longcat_arg_value>
</longcat_tool_call>`

	toolCalls, cleaned := ParseLongcatToolCalls(content)

	if len(toolCalls) != 1 {
		t.Fatalf("expected 1 tool call, got %d", len(toolCalls))
	}
	if toolCalls[0].Function.Name != "execute_command" {
		t.Fatalf("expected function name 'execute_command', got %q", toolCalls[0].Function.Name)
	}
	if toolCalls[0].Type != "function" {
		t.Fatalf("expected type 'function', got %q", toolCalls[0].Type)
	}
	if !strings.HasPrefix(toolCalls[0].ID, "call_longcat_") {
		t.Fatalf("expected ID to start with 'call_longcat_', got %q", toolCalls[0].ID)
	}

	var args map[string]string
	if err := json.Unmarshal([]byte(toolCalls[0].Function.Arguments), &args); err != nil {
		t.Fatalf("failed to parse arguments JSON: %v", err)
	}
	if args["command"] != "git log --oneline -5" {
		t.Fatalf("expected argument 'command' = 'git log --oneline -5', got %q", args["command"])
	}
	if cleaned != "" {
		t.Fatalf("expected empty cleaned content, got %q", cleaned)
	}
}

func TestParseLongcatToolCalls_MultiArgCall(t *testing.T) {
	content := `<longcat_tool_call>write_to_file
<longcat_arg_key>path</longcat_arg_key>
<longcat_arg_value>/tmp/test.txt</longcat_arg_value>
<longcat_arg_key>content</longcat_arg_key>
<longcat_arg_value>hello world</longcat_arg_value>
</longcat_tool_call>`

	toolCalls, _ := ParseLongcatToolCalls(content)

	if len(toolCalls) != 1 {
		t.Fatalf("expected 1 tool call, got %d", len(toolCalls))
	}
	if toolCalls[0].Function.Name != "write_to_file" {
		t.Fatalf("expected function name 'write_to_file', got %q", toolCalls[0].Function.Name)
	}

	var args map[string]string
	if err := json.Unmarshal([]byte(toolCalls[0].Function.Arguments), &args); err != nil {
		t.Fatalf("failed to parse arguments JSON: %v", err)
	}
	if args["path"] != "/tmp/test.txt" {
		t.Fatalf("expected path = '/tmp/test.txt', got %q", args["path"])
	}
	if args["content"] != "hello world" {
		t.Fatalf("expected content = 'hello world', got %q", args["content"])
	}
}

func TestParseLongcatToolCalls_MultipleCalls(t *testing.T) {
	content := `Let me do two things:
<longcat_tool_call>read_file
<longcat_arg_key>path</longcat_arg_key>
<longcat_arg_value>/tmp/a.txt</longcat_arg_value>
</longcat_tool_call>
<longcat_tool_call>read_file
<longcat_arg_key>path</longcat_arg_key>
<longcat_arg_value>/tmp/b.txt</longcat_arg_value>
</longcat_tool_call>`

	toolCalls, cleaned := ParseLongcatToolCalls(content)

	if len(toolCalls) != 2 {
		t.Fatalf("expected 2 tool calls, got %d", len(toolCalls))
	}
	if toolCalls[0].Function.Name != "read_file" || toolCalls[1].Function.Name != "read_file" {
		t.Fatalf("expected both function names to be 'read_file'")
	}

	// Unique IDs
	if toolCalls[0].ID == toolCalls[1].ID {
		t.Fatalf("expected different IDs for each tool call, got same: %q", toolCalls[0].ID)
	}

	if cleaned != "Let me do two things:" {
		t.Fatalf("expected cleaned content 'Let me do two things:', got %q", cleaned)
	}
}

func TestParseLongcatToolCalls_MixedContent(t *testing.T) {
	content := `I'll check the file first.
<longcat_tool_call>execute_command
<longcat_arg_key>command</longcat_arg_key>
<longcat_arg_value>cat /tmp/test.txt</longcat_arg_value>
</longcat_tool_call>
Now let me explain the results.`

	toolCalls, cleaned := ParseLongcatToolCalls(content)

	if len(toolCalls) != 1 {
		t.Fatalf("expected 1 tool call, got %d", len(toolCalls))
	}

	// Cleaned content should have both text parts but no tool call tags
	if !strings.Contains(cleaned, "I'll check the file first.") {
		t.Fatalf("expected cleaned content to contain prefix text")
	}
	if !strings.Contains(cleaned, "Now let me explain the results.") {
		t.Fatalf("expected cleaned content to contain suffix text")
	}
	if strings.Contains(cleaned, "longcat_tool_call") {
		t.Fatalf("cleaned content should not contain longcat tags")
	}
}

func TestParseLongcatToolCalls_NoToolCalls(t *testing.T) {
	content := "This is just regular text without any tool calls."
	toolCalls, cleaned := ParseLongcatToolCalls(content)

	if len(toolCalls) != 0 {
		t.Fatalf("expected 0 tool calls, got %d", len(toolCalls))
	}
	if cleaned != content {
		t.Fatalf("expected cleaned content to equal original content")
	}
}

func TestContainsLongcatToolCall(t *testing.T) {
	if !ContainsLongcatToolCall([]byte("<longcat_tool_call>test</longcat_tool_call>")) {
		t.Fatal("expected true for content containing longcat tag")
	}
	if ContainsLongcatToolCall([]byte("no tool calls here")) {
		t.Fatal("expected false for content without longcat tag")
	}
}

func TestConvertLongcatResponse_NonStream(t *testing.T) {
	response := `{
		"id": "chatcmpl-123",
		"object": "chat.completion",
		"choices": [{
			"index": 0,
			"message": {
				"role": "assistant",
				"content": "Let me run that.\n<longcat_tool_call>execute_command\n<longcat_arg_key>command</longcat_arg_key>\n<longcat_arg_value>ls -la</longcat_arg_value>\n</longcat_tool_call>"
			},
			"finish_reason": "stop"
		}]
	}`

	result := ConvertLongcatResponse([]byte(response))

	r := gjson.ParseBytes(result)

	// Content should be cleaned
	content := r.Get("choices.0.message.content").String()
	if strings.Contains(content, "longcat_tool_call") {
		t.Fatalf("content should not contain longcat tags, got: %s", content)
	}
	if !strings.Contains(content, "Let me run that.") {
		t.Fatalf("content should contain text before tool call, got: %s", content)
	}

	// Should have tool_calls
	toolCalls := r.Get("choices.0.message.tool_calls")
	if !toolCalls.Exists() {
		t.Fatal("expected tool_calls to exist")
	}
	if toolCalls.Get("#").Int() != 1 {
		t.Fatalf("expected 1 tool call, got %d", toolCalls.Get("#").Int())
	}
	if toolCalls.Get("0.function.name").String() != "execute_command" {
		t.Fatalf("expected function name 'execute_command', got %q", toolCalls.Get("0.function.name").String())
	}
	if toolCalls.Get("0.type").String() != "function" {
		t.Fatalf("expected type 'function', got %q", toolCalls.Get("0.type").String())
	}

	// finish_reason should be tool_calls
	if r.Get("choices.0.finish_reason").String() != "tool_calls" {
		t.Fatalf("expected finish_reason 'tool_calls', got %q", r.Get("choices.0.finish_reason").String())
	}
}

func TestConvertLongcatResponse_NoToolCalls(t *testing.T) {
	response := `{
		"id": "chatcmpl-123",
		"choices": [{
			"index": 0,
			"message": {"role": "assistant", "content": "Hello, how can I help?"},
			"finish_reason": "stop"
		}]
	}`

	result := ConvertLongcatResponse([]byte(response))

	r := gjson.ParseBytes(result)
	if r.Get("choices.0.message.content").String() != "Hello, how can I help?" {
		t.Fatal("content should be unchanged")
	}
	if r.Get("choices.0.message.tool_calls").Exists() {
		t.Fatal("tool_calls should not exist when no longcat tags")
	}
	if r.Get("choices.0.finish_reason").String() != "stop" {
		t.Fatal("finish_reason should remain 'stop'")
	}
}

func TestConvertLongcatStreamChunk_CompleteInOneChunk(t *testing.T) {
	chunk := `{"id":"chatcmpl-1","choices":[{"index":0,"delta":{"content":"<longcat_tool_call>execute_command\n<longcat_arg_key>command</longcat_arg_key>\n<longcat_arg_value>pwd</longcat_arg_value>\n</longcat_tool_call>"},"finish_reason":null}]}`

	result := ConvertLongcatStreamChunk([]byte(chunk))

	r := gjson.ParseBytes(result)

	// Content should be removed or empty
	content := r.Get("choices.0.delta.content")
	if content.Exists() && content.String() != "" {
		t.Fatalf("content should be empty or deleted, got: %s", content.String())
	}

	// Should have tool_calls
	if !r.Get("choices.0.delta.tool_calls").Exists() {
		t.Fatal("expected tool_calls in delta")
	}
	if r.Get("choices.0.delta.tool_calls.0.function.name").String() != "execute_command" {
		t.Fatalf("expected function name 'execute_command'")
	}
}

func TestLongcatStreamAccumulator_CompleteInOneChunk(t *testing.T) {
	acc := NewLongcatStreamAccumulator()
	chunk := []byte(`{"id":"1","choices":[{"index":0,"delta":{"content":"<longcat_tool_call>execute_command\n<longcat_arg_key>command</longcat_arg_key>\n<longcat_arg_value>pwd</longcat_arg_value>\n</longcat_tool_call>"},"finish_reason":null}]}`)

	results := acc.ProcessChunk(chunk)

	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}

	r := gjson.ParseBytes(results[0])
	if !r.Get("choices.0.delta.tool_calls").Exists() {
		t.Fatal("expected tool_calls in output")
	}
}

func TestLongcatStreamAccumulator_SpanMultipleChunks(t *testing.T) {
	acc := NewLongcatStreamAccumulator()

	// Chunk 1: start of tool call
	chunk1 := []byte(`{"id":"1","choices":[{"index":0,"delta":{"content":"<longcat_tool_call>execute_command\n<longcat_arg_key>command</longcat_arg_key>"},"finish_reason":null}]}`)
	// Chunk 2: rest of tool call
	chunk2 := []byte(`{"id":"1","choices":[{"index":0,"delta":{"content":"\n<longcat_arg_value>git status</longcat_arg_value>\n</longcat_tool_call>"},"finish_reason":null}]}`)

	results1 := acc.ProcessChunk(chunk1)
	if len(results1) != 0 {
		t.Fatalf("expected 0 results from partial chunk, got %d", len(results1))
	}

	results2 := acc.ProcessChunk(chunk2)
	if len(results2) == 0 {
		t.Fatal("expected results after complete tool call")
	}

	r := gjson.ParseBytes(results2[0])
	if !r.Get("choices.0.delta.tool_calls").Exists() {
		t.Fatal("expected tool_calls in output")
	}
	if r.Get("choices.0.delta.tool_calls.0.function.name").String() != "execute_command" {
		t.Fatal("expected function name 'execute_command'")
	}
}

func TestLongcatStreamAccumulator_PrefixContent(t *testing.T) {
	acc := NewLongcatStreamAccumulator()

	// Chunk with text before tool call start (tool call spans chunks)
	chunk1 := []byte(`{"id":"1","choices":[{"index":0,"delta":{"content":"Let me check. <longcat_tool_call>execute_command\n<longcat_arg_key>command</longcat_arg_key>"},"finish_reason":null}]}`)
	chunk2 := []byte(`{"id":"1","choices":[{"index":0,"delta":{"content":"\n<longcat_arg_value>ls</longcat_arg_value>\n</longcat_tool_call>"},"finish_reason":null}]}`)

	results1 := acc.ProcessChunk(chunk1)
	// Should emit the prefix content
	if len(results1) != 1 {
		t.Fatalf("expected 1 result (prefix content), got %d", len(results1))
	}
	r1 := gjson.ParseBytes(results1[0])
	if !strings.Contains(r1.Get("choices.0.delta.content").String(), "Let me check.") {
		t.Fatal("expected prefix content in first result")
	}

	results2 := acc.ProcessChunk(chunk2)
	if len(results2) == 0 {
		t.Fatal("expected tool call result after accumulation")
	}
}

func TestLongcatStreamAccumulator_Passthrough(t *testing.T) {
	acc := NewLongcatStreamAccumulator()
	chunk := []byte(`{"id":"1","choices":[{"index":0,"delta":{"content":"Hello world"},"finish_reason":null}]}`)

	results := acc.ProcessChunk(chunk)
	if len(results) != 1 {
		t.Fatalf("expected 1 passthrough result, got %d", len(results))
	}
	if string(results[0]) != string(chunk) {
		t.Fatal("expected passthrough to return original chunk")
	}
}

func TestConvertLongcatResponse_ReasoningContent(t *testing.T) {
	// Simulate longcat-thinking model: content is null, tool call XML is in reasoning_content
	response := `{
		"id": "chatcmpl-123",
		"object": "chat.completion",
		"choices": [{
			"index": 0,
			"message": {
				"role": "assistant",
				"content": null,
				"reasoning_content": "Let me check the files.\n<longcat_tool_call>list_files\n<longcat_arg_key>path</longcat_arg_key>\n<longcat_arg_value>.</longcat_arg_value>\n<longcat_arg_key>recursive</longcat_arg_key>\n<longcat_arg_value>true</longcat_arg_value>\n</longcat_tool_call>"
			},
			"finish_reason": "stop"
		}]
	}`

	result := ConvertLongcatResponse([]byte(response))
	r := gjson.ParseBytes(result)

	// Should have tool_calls
	toolCalls := r.Get("choices.0.message.tool_calls")
	if !toolCalls.Exists() {
		t.Fatal("expected tool_calls to exist")
	}
	if toolCalls.Get("#").Int() != 1 {
		t.Fatalf("expected 1 tool call, got %d", toolCalls.Get("#").Int())
	}
	if toolCalls.Get("0.function.name").String() != "list_files" {
		t.Fatalf("expected function name 'list_files', got %q", toolCalls.Get("0.function.name").String())
	}

	// reasoning_content should be cleaned
	rc := r.Get("choices.0.message.reasoning_content").String()
	if strings.Contains(rc, "longcat_tool_call") {
		t.Fatalf("reasoning_content should not contain longcat tags, got: %s", rc)
	}
	if !strings.Contains(rc, "Let me check the files.") {
		t.Fatalf("reasoning_content should contain text before tool call, got: %s", rc)
	}

	// content should be set to empty string (was null)
	content := r.Get("choices.0.message.content")
	if !content.Exists() {
		t.Fatal("content should exist after conversion")
	}
	if content.String() != "" {
		t.Fatalf("content should be empty string, got %q", content.String())
	}

	// finish_reason should be tool_calls
	if r.Get("choices.0.finish_reason").String() != "tool_calls" {
		t.Fatalf("expected finish_reason 'tool_calls', got %q", r.Get("choices.0.finish_reason").String())
	}
}

func TestConvertLongcatStreamChunk_ReasoningContent(t *testing.T) {
	// Complete tool call in delta.reasoning_content, delta.content absent
	chunk := `{"id":"chatcmpl-1","choices":[{"index":0,"delta":{"reasoning_content":"<longcat_tool_call>execute_command\n<longcat_arg_key>command</longcat_arg_key>\n<longcat_arg_value>pwd</longcat_arg_value>\n</longcat_tool_call>"},"finish_reason":null}]}`

	result := ConvertLongcatStreamChunk([]byte(chunk))
	r := gjson.ParseBytes(result)

	// reasoning_content should be removed (it was only tool call xml)
	rc := r.Get("choices.0.delta.reasoning_content")
	if rc.Exists() && rc.String() != "" {
		t.Fatalf("reasoning_content should be empty or deleted, got: %s", rc.String())
	}

	// Should have tool_calls
	if !r.Get("choices.0.delta.tool_calls").Exists() {
		t.Fatal("expected tool_calls in delta")
	}
	if r.Get("choices.0.delta.tool_calls.0.function.name").String() != "execute_command" {
		t.Fatalf("expected function name 'execute_command'")
	}
}

func TestLongcatStreamAccumulator_ReasoningContentSpanChunks(t *testing.T) {
	acc := NewLongcatStreamAccumulator()

	// Chunk 1: start of tool call in reasoning_content (no content field)
	chunk1 := []byte(`{"id":"1","choices":[{"index":0,"delta":{"reasoning_content":"<longcat_tool_call>execute_command\n<longcat_arg_key>command</longcat_arg_key>"},"finish_reason":null}]}`)
	// Chunk 2: rest of tool call in reasoning_content
	chunk2 := []byte(`{"id":"1","choices":[{"index":0,"delta":{"reasoning_content":"\n<longcat_arg_value>git status</longcat_arg_value>\n</longcat_tool_call>"},"finish_reason":null}]}`)

	results1 := acc.ProcessChunk(chunk1)
	if len(results1) != 0 {
		t.Fatalf("expected 0 results from partial chunk, got %d", len(results1))
	}

	results2 := acc.ProcessChunk(chunk2)
	if len(results2) == 0 {
		t.Fatal("expected results after complete tool call")
	}

	r := gjson.ParseBytes(results2[0])
	if !r.Get("choices.0.delta.tool_calls").Exists() {
		t.Fatal("expected tool_calls in output")
	}
	if r.Get("choices.0.delta.tool_calls.0.function.name").String() != "execute_command" {
		t.Fatal("expected function name 'execute_command'")
	}
}
