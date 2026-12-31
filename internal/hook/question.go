package hook

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"slices"

	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// askTool is the only tool whose permission request this hook may allow.
const askTool = "AskUserQuestion"

// question holds Claude's question until it's answered in a panel or over. Its
// dialog stays usable in the terminal meanwhile.
func (h *Hook) question(ctx context.Context, block string, in input) int {
	var asked struct {
		Questions []wire.Question `json:"questions"`
	}
	if in.ToolName != askTool || json.Unmarshal(in.ToolInput, &asked) != nil || len(asked.Questions) == 0 ||
		slices.ContainsFunc(asked.Questions, func(q wire.Question) bool { return q.Text == "" }) {
		return 0
	}
	id := rand.Text()
	return h.hold(ctx, block, "question", func(ctx context.Context, c *wire.Client, call wire.HookCall) (int, bool) {
		var got wire.HookAnswers
		held := wire.HookQuestion{HookCall: call, ID: id, Questions: asked.Questions}
		if err := c.Call(ctx, wire.MethodHookQuestion, held, &got); err != nil {
			return 0, notTaken(err)
		}
		if got.Over || len(got.Answers) == 0 {
			return 0, true
		}
		out, err := answered(in.ToolInput, got.Answers)
		if err != nil || ctx.Err() != nil {
			return 0, true
		}
		if _, err := h.stdout.Write(append(out, '\n')); err != nil {
			return 0, true
		}
		confirming, cancel := context.WithTimeout(ctx, h.limit)
		defer cancel()
		_ = c.Call(confirming, wire.MethodHookQuestionDone, wire.HookQuestionDone{ID: id}, nil)
		return 0, true
	})
}

// answered allows the call with its input as it came, plus the answers.
func answered(toolInput json.RawMessage, answers map[string]string) ([]byte, error) {
	var updated map[string]json.RawMessage
	if err := json.Unmarshal(toolInput, &updated); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(answers)
	if err != nil {
		return nil, err
	}
	updated["answers"] = raw
	return json.Marshal(object{"hookSpecificOutput": object{
		"hookEventName": "PermissionRequest",
		"decision":      object{"behavior": "allow", "updatedInput": updated},
	}})
}
