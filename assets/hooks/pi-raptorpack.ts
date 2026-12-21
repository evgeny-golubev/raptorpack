// Installed by RaptorPack: gives Pi the texts that wait for it.
import { execFile } from "node:child_process";

const binary = "RAPTORPACK_BINARY";

function hook(...args) {
	return new Promise((resolve) => {
		const options = { timeout: 5_000, killSignal: "SIGKILL" };
		execFile(binary, ["hook", "pi", ...args], options, (error, stdout) => resolve(error ? "" : stdout));
	});
}

export default function (pi) {
	if (!process.env.REX_BLOCK) return;
	let timer, checking = false, working = false, compactingUntil = 0;

	// Pi loses a message that comes while it compacts.
	const ready = () => timer && Date.now() >= compactingUntil;

	async function check() {
		if (checking || !ready()) return;
		checking = true;
		try {
			const text = JSON.parse((await hook()) || "null");
			if (text && ready()) {
				// Pi ignores deliverAs when idle. Without it, a text that meets a turn
				// just starting fails where we can't see it.
				pi.sendUserMessage(text.text, { deliverAs: "steer" });
				await hook("done", text.id);
			}
		} catch {
			// Not confirmed, so the text is offered again.
		} finally {
			checking = false;
		}
	}

	function stop() {
		clearInterval(timer);
		timer = undefined;
	}

	pi.on("session_start", () => {
		stop();
		timer = setInterval(() => {
			if (!working) check();
		}, 5_000);
		timer.unref();
	});
	pi.on("session_shutdown", stop);

	// The handlers return nothing, since Pi waits for a promise.
	pi.on("agent_start", () => {
		working = true;
		compactingUntil = 0;
		check();
	});
	pi.on("tool_execution_end", () => {
		check();
	});
	pi.on("turn_end", () => {
		check();
	});
	pi.on("agent_end", () => {
		working = false;
		check();
	});

	// No event tells that compacting failed or was cancelled, hence the limit.
	pi.on("session_before_compact", () => {
		compactingUntil = Date.now() + 120_000;
	});
	pi.on("session_compact", () => {
		compactingUntil = 0;
	});
}
