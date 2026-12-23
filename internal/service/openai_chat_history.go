package service

import (
	"strings"

	"ragflow/internal/common"
)

// envOpenAIChatKeepHistory makes the OpenAI-compatible chat endpoint keep the
// whole conversation the client sends instead of only its last message, so a
// follow-up question is answered with the earlier turns as context. Off by
// default. The chat pipeline still trims the conversation to the model's
// context window.
const envOpenAIChatKeepHistory = "OPENAI_CHAT_KEEP_HISTORY"

// clientToolKeys are the OpenAI tool-calling fields a client puts on its own
// history messages.
var clientToolKeys = []string{"tool_calls", "function_call", "tool_call_id"}

// openAIChatConversation returns the messages the endpoint passes on: the
// conversation without the client's tool-calling turns when
// OPENAI_CHAT_KEEP_HISTORY is on, otherwise only the last message.
func openAIChatConversation(messages []map[string]interface{}) []map[string]interface{} {
	if len(messages) == 0 {
		return messages
	}
	if !common.GetEnvBool(envOpenAIChatKeepHistory, false) {
		return messages[len(messages)-1:]
	}
	return withoutClientToolTurns(messages)
}

// withoutClientToolTurns drops the tool calls and tool results a client sent
// as part of its own history. They belong to tools the client ran, not to
// this chat assistant, and its model rejects them, which ends the stream with
// an empty answer. Tool or function messages are dropped, assistant messages
// that carry only tool calls are dropped, and tool-calling fields are removed
// from the messages that remain. The assistant's own MCP tools are not
// affected: the pipeline adds them after this point.
func withoutClientToolTurns(messages []map[string]interface{}) []map[string]interface{} {
	out := make([]map[string]interface{}, 0, len(messages))
	for _, m := range messages {
		role, _ := m["role"].(string)
		if role == "tool" || role == "function" {
			continue
		}
		if !hasClientToolKey(m) {
			out = append(out, m)
			continue
		}
		if role == "assistant" {
			text, err := NormalizeOpenAIMessageContent(m["content"])
			if err == nil && strings.TrimSpace(text) == "" {
				continue
			}
		}
		kept := make(map[string]interface{}, len(m))
		for k, v := range m {
			kept[k] = v
		}
		for _, k := range clientToolKeys {
			delete(kept, k)
		}
		out = append(out, kept)
	}
	return out
}

func hasClientToolKey(m map[string]interface{}) bool {
	for _, k := range clientToolKeys {
		if _, ok := m[k]; ok {
			return true
		}
	}
	return false
}
