package hook

import "github.com/evgeny-golubev/raptorpack/internal/agent"

const maxWait = 24000 // bytes that the waiter prints

type object = map[string]any

// format makes what an agent reads from the hook's output.
type format func(claim, text string) any

// formats are the agents' events. Codex and agy ignore an output with a field
// they don't know.
var formats = map[agent.Kind]map[string]format{
	agent.Claude: {"post-tool": addContext("PostToolUse")},
	agent.Codex: {
		"session-start": addContext("SessionStart"),
		"pre-tool":      addContext("PreToolUse"),
		"post-tool":     addContext("PostToolUse"),
		"stop":          goOn("block"),
	},
	agent.Agy: {
		"pre-invocation": func(_, text string) any {
			return object{"injectSteps": []object{{"systemMessage": object{"systemMessage": text}}}}
		},
		"stop": goOn("continue"),
	},
}

func addContext(event string) format {
	return func(_, text string) any {
		return object{"hookSpecificOutput": object{"hookEventName": event, "additionalContext": text}}
	}
}

func goOn(decision string) format {
	return func(_, text string) any { return object{"decision": decision, "reason": text} }
}

func forPlugin(claim, text string) any { return object{"id": claim, "text": text} }
