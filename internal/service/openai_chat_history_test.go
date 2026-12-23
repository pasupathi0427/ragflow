package service

import (
	"reflect"
	"testing"
)

func followUpConversation() []map[string]interface{} {
	return []map[string]interface{}{
		{"role": "system", "content": "You are the HR assistant."},
		{"role": "user", "content": "when is the next holiday for bangalore ?"},
		{"role": "assistant", "content": "Christmas Day on 25 December 2026."},
		{"role": "user", "content": "for other locations ??"},
	}
}

func TestOpenAIChatConversation_DefaultKeepsLastMessage(t *testing.T) {
	t.Setenv(envOpenAIChatKeepHistory, "")
	got := openAIChatConversation(followUpConversation())
	want := []map[string]interface{}{{"role": "user", "content": "for other locations ??"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("openAIChatConversation = %#v, want only the last message", got)
	}
}

func TestOpenAIChatConversation_KeepHistoryKeepsAllMessages(t *testing.T) {
	t.Setenv(envOpenAIChatKeepHistory, "true")
	in := followUpConversation()
	got := openAIChatConversation(in)
	if !reflect.DeepEqual(got, in) {
		t.Fatalf("openAIChatConversation = %#v, want the whole conversation", got)
	}
}

func TestOpenAIChatConversation_InvalidValueKeepsDefault(t *testing.T) {
	t.Setenv(envOpenAIChatKeepHistory, "sometimes")
	if got := openAIChatConversation(followUpConversation()); len(got) != 1 {
		t.Fatalf("len = %d, want 1 for an invalid setting", len(got))
	}
}

func TestOpenAIChatConversation_Empty(t *testing.T) {
	t.Setenv(envOpenAIChatKeepHistory, "true")
	if got := openAIChatConversation(nil); len(got) != 0 {
		t.Fatalf("len = %d, want 0", len(got))
	}
	t.Setenv(envOpenAIChatKeepHistory, "")
	if got := openAIChatConversation([]map[string]interface{}{}); len(got) != 0 {
		t.Fatalf("len = %d, want 0", len(got))
	}
}

// With history kept, the existing filter still drops the client's system
// prompt, so the pipeline gets the user/assistant turns ending in the
// follow-up question.
func TestOpenAIChatConversation_KeepHistoryThenFilter(t *testing.T) {
	t.Setenv(envOpenAIChatKeepHistory, "true")
	svc := &OpenAIChatService{}
	got := svc.filterMessages(openAIChatConversation(followUpConversation()))
	want := []map[string]interface{}{
		{"role": "user", "content": "when is the next holiday for bangalore ?"},
		{"role": "assistant", "content": "Christmas Day on 25 December 2026."},
		{"role": "user", "content": "for other locations ??"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("filterMessages(conversation) = %#v, want %#v", got, want)
	}
}

// toolHistoryConversation is what One UI sends after an earlier turn ran its
// own tools: tool-call-only assistant messages and tool results.
func toolHistoryConversation() []map[string]interface{} {
	return []map[string]interface{}{
		{"role": "system", "content": "You are the HR assistant."},
		{"role": "user", "content": "at wt time i logged out yesterday?"},
		{"role": "assistant", "content": "", "tool_calls": []interface{}{
			map[string]interface{}{"id": "fc_1", "type": "function", "function": map[string]interface{}{"name": "list_available_skills", "arguments": "{}"}},
		}},
		{"role": "tool", "tool_call_id": "fc_1", "content": []interface{}{
			map[string]interface{}{"type": "text", "text": "<available_skills>...</available_skills>"},
		}},
		{"role": "assistant", "content": nil, "tool_calls": []interface{}{
			map[string]interface{}{"id": "fc_2", "type": "function", "function": map[string]interface{}{"name": "cosec_my_attendance", "arguments": "{}"}},
		}},
		{"role": "tool", "tool_call_id": "fc_2", "content": "{\"last_out\":\"18:18\"}"},
		{"role": "function", "name": "legacy", "content": "{}"},
		{"role": "assistant", "content": "Yesterday you logged out at 18:18."},
		{"role": "user", "content": "if a person gets hired by my referral do i get any bonus ?"},
	}
}

func TestOpenAIChatConversation_KeepHistoryDropsClientToolTurns(t *testing.T) {
	t.Setenv(envOpenAIChatKeepHistory, "true")
	got := openAIChatConversation(toolHistoryConversation())
	want := []map[string]interface{}{
		{"role": "system", "content": "You are the HR assistant."},
		{"role": "user", "content": "at wt time i logged out yesterday?"},
		{"role": "assistant", "content": "Yesterday you logged out at 18:18."},
		{"role": "user", "content": "if a person gets hired by my referral do i get any bonus ?"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("openAIChatConversation = %#v, want %#v", got, want)
	}
}

// An assistant message with both text and tool calls keeps its text; the
// tool-calling fields go, and the caller's messages are not modified.
func TestOpenAIChatConversation_KeepHistoryStripsToolFieldsFromTextTurns(t *testing.T) {
	t.Setenv(envOpenAIChatKeepHistory, "true")
	calls := []interface{}{map[string]interface{}{"id": "fc_1", "type": "function"}}
	in := []map[string]interface{}{
		{"role": "user", "content": "check my leave"},
		{"role": "assistant", "content": []interface{}{map[string]interface{}{"type": "text", "text": "Checking."}}, "tool_calls": calls},
		{"role": "user", "content": "and the policy?", "tool_call_id": "stray"},
	}
	got := openAIChatConversation(in)
	want := []map[string]interface{}{
		{"role": "user", "content": "check my leave"},
		{"role": "assistant", "content": []interface{}{map[string]interface{}{"type": "text", "text": "Checking."}}},
		{"role": "user", "content": "and the policy?"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("openAIChatConversation = %#v, want %#v", got, want)
	}
	if _, ok := in[1]["tool_calls"]; !ok {
		t.Fatal("input message was modified")
	}
}

func TestOpenAIChatConversation_DefaultIgnoresToolHistory(t *testing.T) {
	t.Setenv(envOpenAIChatKeepHistory, "")
	got := openAIChatConversation(toolHistoryConversation())
	want := []map[string]interface{}{{"role": "user", "content": "if a person gets hired by my referral do i get any bonus ?"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("openAIChatConversation = %#v, want only the last message", got)
	}
}

// After the existing normalize and filter steps the pipeline gets only
// user/assistant text turns ending in the question, with no tool-calling
// fields left for the model to reject.
func TestOpenAIChatConversation_KeepHistoryToolTurnsThenFilter(t *testing.T) {
	t.Setenv(envOpenAIChatKeepHistory, "true")
	normalized, err := normalizeOpenAIMessages(openAIChatConversation(toolHistoryConversation()))
	if err != nil {
		t.Fatalf("normalizeOpenAIMessages: %v", err)
	}
	got := (&OpenAIChatService{}).filterMessages(normalized)
	want := []map[string]interface{}{
		{"role": "user", "content": "at wt time i logged out yesterday?"},
		{"role": "assistant", "content": "Yesterday you logged out at 18:18."},
		{"role": "user", "content": "if a person gets hired by my referral do i get any bonus ?"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("filterMessages(conversation) = %#v, want %#v", got, want)
	}
}
