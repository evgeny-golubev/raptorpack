package setup

import "github.com/evgeny-golubev/raptorpack/assets"

// piStatus has the file name that 1.x told its users to take, or Pi would load
// the extension twice.
func piStatus(env Env) Item {
	return agentItem(env, Item{
		ID: idPiStatus, Title: "Pi status", program: "pi", byHand: true,
		Note:        "Type `/reload` in each Pi that runs, or restart it.",
		unavailable: func() string { return notInstalled(env, "pi") },
	}, "PI_CODING_AGENT_DIR", ".pi/agent", wholeFile("extensions/rex-status.ts", assets.PiStatus))
}
