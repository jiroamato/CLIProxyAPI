package executor

import (
	"bytes"
	"net/http"
	"strings"
	"testing"

	"github.com/MoeForge/moego/ojson"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/translator"
)

func parseCompatResponsesSSE(t *testing.T, raw string) ([]string, []ojson.Result) {
	t.Helper()
	var names []string
	var payloads []ojson.Result
	for _, block := range strings.Split(strings.TrimSpace(raw), "\n\n") {
		if strings.TrimSpace(block) == "" {
			continue
		}
		var eventName, dataLine string
		for _, line := range strings.Split(block, "\n") {
			if strings.HasPrefix(line, "event:") {
				eventName = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			} else if strings.HasPrefix(line, "data:") {
				dataLine = strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			}
		}
		if dataLine == "" {
			continue
		}
		parsed := ojson.Parse(dataLine)
		if eventName == "" {
			eventName = parsed.Get("type").String()
		}
		names = append(names, eventName)
		payloads = append(payloads, parsed)
	}
	return names, payloads
}

func TestOpenAICompatExecutorResponsesEarlyFinishTermination(t *testing.T) {
	request := []byte(`{"model":"test","input":"fixture","stream":true,"tools":[{"type":"function","name":"probe"}]}`)
	const first = `data: {"id":"r1","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"probe","arguments":"{"}}]},"finish_reason":"tool_calls"}]}` + "\n\n"

	t.Run("valid continuation with null finish reason and clean EOF", func(t *testing.T) {
		const tail = `data: {"id":"r1","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"model\":\"x\"}"}}]},"finish_reason":null}]}` + "\n\n"
		out, err := executeCompatPatch(t, first+tail, request)
		names, events := parseCompatResponsesSSE(t, out)
		if err != nil {
			t.Fatalf("valid continuation failed: %v, events=%v", err, names)
		}
		const wantArgs = `{"model":"x"}`
		if len(names) < 3 || strings.Join(names[len(names)-3:], " ") != "response.function_call_arguments.done response.output_item.done response.completed" {
			t.Fatalf("unexpected terminal events: %v", names)
		}
		for i, path := range []string{"arguments", "item.arguments", "response.output.0.arguments"} {
			if got := events[len(events)-3+i].Get(path).String(); got != wantArgs {
				t.Fatalf("%s = %q, want %q", path, got, wantArgs)
			}
		}
	})

	t.Run("incomplete arguments at DONE", func(t *testing.T) {
		out, err := executeCompatPatch(t, first+compatPatchDone, request)
		names, _ := parseCompatResponsesSSE(t, out)
		status, ok := err.(interface{ StatusCode() int })
		if !ok || status.StatusCode() != http.StatusBadGateway || strings.Contains(err.Error(), "apply_patch") {
			t.Fatalf("want a tool stream gateway error, got %v, events=%v", err, names)
		}
		if truncated, ok := err.(cliproxyexecutor.StreamTruncatedError); !ok || !truncated.IsStreamTruncated() {
			t.Fatalf("incomplete tool call must not trigger credential cooldown or replay: %v", err)
		}
		for _, name := range names {
			switch name {
			case "response.function_call_arguments.done", "response.output_item.done", "response.completed", "response.incomplete":
				t.Fatalf("incomplete arguments emitted %s, events=%v", name, names)
			}
		}
	})
}

func TestOpenAICompatExecutorResponsesEarlyFinishReasonToolCall(t *testing.T) {
	request := []byte(`{"model":"compatible-model","input":"fixture","stream":true,"tools":[{"type":"function","name":"probe","parameters":{"type":"object","properties":{"model":{"type":"string"}}}}]}`)
	reply := strings.Join([]string{
		`data: {"id":"chatcmpl-1","object":"chat.completion.chunk","created":1,"model":"compatible-model","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"type":"function","id":"call_1","function":{"name":"probe","arguments":"{"}}]},"finish_reason":"tool_calls"}]}`,
		"",
		`data: {"id":"chatcmpl-1","object":"chat.completion.chunk","created":1,"model":"compatible-model","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"model\":\"x\"}"}}]},"finish_reason":"tool_calls"}]}`,
		"",
		`data: {"id":"chatcmpl-1","object":"chat.completion.chunk","created":1,"model":"compatible-model","choices":[],"usage":{"prompt_tokens":5,"completion_tokens":3,"total_tokens":8}}`,
		"",
		"data: [DONE]",
		"",
	}, "\n")

	exec, auth, _ := newApplyPatchCompatTestExecutor(t, reply)
	result, errExecuteStream := exec.ExecuteStream(t.Context(), auth, cliproxyexecutor.Request{Model: "compatible-model", Payload: request}, cliproxyexecutor.Options{
		SourceFormat:    translator.FormatOpenAIResponse,
		ResponseFormat:  translator.FormatOpenAIResponse,
		OriginalRequest: request,
		Stream:          true,
	})
	if errExecuteStream != nil {
		t.Fatal(errExecuteStream)
	}

	var output bytes.Buffer
	for chunk := range result.Chunks {
		if chunk.Err != nil {
			t.Fatalf("unexpected stream error: %v", chunk.Err)
		}
		output.Write(chunk.Payload)
	}

	names, payloads := parseCompatResponsesSSE(t, output.String())
	var deltas []string
	var argsDone, itemDone, completed ojson.Result
	doneSeen := false
	for i, name := range names {
		data := payloads[i]
		switch name {
		case "response.function_call_arguments.delta":
			if doneSeen {
				t.Fatalf("argument delta %q arrived after done event; events=%v", data.Get("delta").String(), names)
			}
			deltas = append(deltas, data.Get("delta").String())
		case "response.function_call_arguments.done":
			doneSeen = true
			argsDone = data
		case "response.output_item.done":
			doneSeen = true
			itemDone = data
		case "response.completed":
			completed = data
		}
	}

	const wantArgs = `{"model":"x"}`
	if got := strings.Join(deltas, ""); got != wantArgs {
		t.Fatalf("joined argument deltas = %q, want %q (deltas=%v)", got, wantArgs, deltas)
	}
	if got := argsDone.Get("arguments").String(); got != wantArgs {
		t.Fatalf("function_call_arguments.done arguments = %q, want %q", got, wantArgs)
	}
	if got := itemDone.Get("item.arguments").String(); got != wantArgs {
		t.Fatalf("output_item.done item.arguments = %q, want %q", got, wantArgs)
	}
	if got := completed.Get("response.output.0.arguments").String(); got != wantArgs {
		t.Fatalf("response.completed arguments = %q, want %q", got, wantArgs)
	}
	if got := completed.Get("response.usage.total_tokens").Int(); got != 8 {
		t.Fatalf("response.usage.total_tokens = %d, want 8", got)
	}
}

func TestOpenAICompatExecutorResponsesIncompleteToolEOFStillFails(t *testing.T) {
	request := []byte(`{"model":"compatible-model","input":"fixture","stream":true,"tools":[{"type":"function","name":"probe","parameters":{"type":"object","properties":{"model":{"type":"string"}}}}]}`)
	reply := `data: {"id":"chatcmpl-trunc","object":"chat.completion.chunk","created":1,"model":"compatible-model","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"type":"function","id":"call_1","function":{"name":"probe","arguments":"{"}}]},"finish_reason":"tool_calls"}]}` + "\n\n"

	exec, auth, _ := newApplyPatchCompatTestExecutor(t, reply)
	result, errExecuteStream := exec.ExecuteStream(t.Context(), auth, cliproxyexecutor.Request{Model: "compatible-model", Payload: request}, cliproxyexecutor.Options{
		SourceFormat:    translator.FormatOpenAIResponse,
		ResponseFormat:  translator.FormatOpenAIResponse,
		OriginalRequest: request,
		Stream:          true,
	})
	if errExecuteStream != nil {
		t.Fatal(errExecuteStream)
	}

	var output bytes.Buffer
	var sawErr bool
	for chunk := range result.Chunks {
		if chunk.Err != nil {
			sawErr = true
			continue
		}
		output.Write(chunk.Payload)
	}
	if !sawErr {
		t.Fatalf("expected truncated incomplete-JSON tool call EOF to fail, got output=%q", output.String())
	}
	if strings.Contains(output.String(), `"type":"response.completed"`) {
		t.Fatalf("truncated incomplete-JSON tool call emitted response.completed: %q", output.String())
	}
}
