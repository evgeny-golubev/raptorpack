package hook

import "github.com/evgeny-golubev/raptorpack/internal/agent"

const maxWait = 24000 // bytes that the waiter prints

type object = map[string]any

// format makes what an agent reads from the hook's output.
type format func(claim, text string) any

// formats are the agents' events. agy ignores an output with a field it doesn't know.
var formats = map[agent.Kind]map[string]format{
	agent.Claude: {"post-tool": func(_, text string) any {
		return object{"hookSpecificOutput": object{"hookEventName": "PostToolUse", "additionalContext": text}}
	}},
	agent.Agy: {
		"pre-invocation": func(_, text string) any {
			return object{"injectSteps": []object{{"systemMessage": object{"systemMessage": text}}}}
		},
		"stop": func(_, text string) any { return object{"decision": "continue", "reason": text} },
	},
}

// codexEvents only tell the daemon Codex's session.
var codexEvents = map[string]bool{"session-start": true, "pre-tool": true, "post-tool": true, "stop": true}

func forPlugin(claim, text string) any { return object{"id": claim, "text": text} }
