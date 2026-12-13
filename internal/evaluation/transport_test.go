package evaluation

import "testing"

func TestReadUsageAcceptsNestedDetailsWithoutDoubleCounting(t *testing.T) {
	for _, test := range []struct {
		name, provider, body string
		input, output        int
	}{
		{
			name: "OpenAI response with cached and reasoning details", provider: "openai",
			body:  `{"usage":{"prompt_tokens":994,"completion_tokens":168,"total_tokens":1162,"prompt_tokens_details":{"cached_tokens":100,"cache_write_tokens":0,"audio_tokens":0},"completion_tokens_details":{"reasoning_tokens":66,"audio_tokens":0,"accepted_prediction_tokens":0,"rejected_prediction_tokens":0}}}`,
			input: 994, output: 168,
		},
		{
			name: "Claude response with cache details", provider: "claude",
			body:  `{"usage":{"input_tokens":100,"output_tokens":20,"cache_creation_input_tokens":25,"cache_read_input_tokens":50,"cache_creation":{"ephemeral_5m_input_tokens":25,"ephemeral_1h_input_tokens":0},"server_tool_use":{"web_search_requests":0}}}`,
			input: 175, output: 20,
		},
		{
			name: "zero usage is reported usage", provider: "openai",
			body: `{"usage":{"prompt_tokens":0,"completion_tokens":0,"prompt_tokens_details":null,"completion_tokens_details":null}}`,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			input, output, reported := readUsage(test.provider, []byte(test.body))
			if !reported || input != test.input || output != test.output {
				t.Fatalf("usage = %d/%d, reported=%v; want %d/%d", input, output, reported, test.input, test.output)
			}
		})
	}
}

func TestReadUsageKeepsMalformedCountsUnknown(t *testing.T) {
	for _, test := range []struct{ name, provider, body string }{
		{"missing usage", "openai", `{}`},
		{"null usage", "openai", `{"usage":null}`},
		{"missing output", "openai", `{"usage":{"prompt_tokens":10}}`},
		{"null count", "openai", `{"usage":{"prompt_tokens":null,"completion_tokens":5}}`},
		{"negative count", "openai", `{"usage":{"prompt_tokens":-1,"completion_tokens":5}}`},
		{"string count", "openai", `{"usage":{"prompt_tokens":"10","completion_tokens":5}}`},
		{"fractional count", "openai", `{"usage":{"prompt_tokens":1.5,"completion_tokens":5}}`},
		{"overflowing count", "openai", `{"usage":{"prompt_tokens":9999999999999999999999,"completion_tokens":5}}`},
		{"negative cache count", "claude", `{"usage":{"input_tokens":10,"output_tokens":5,"cache_read_input_tokens":-1}}`},
		{"wrong cache count type", "claude", `{"usage":{"input_tokens":10,"output_tokens":5,"cache_creation_input_tokens":{}}}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			input, output, reported := readUsage(test.provider, []byte(test.body))
			if reported || input != 0 || output != 0 {
				t.Fatalf("malformed usage accepted: %d/%d, reported=%v", input, output, reported)
			}
		})
	}
}
