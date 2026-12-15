// Installed by raptorpack: gives OpenCode 1 the texts that wait for it.
import { execFile } from "node:child_process";

const binary = "RAPTORPACK_BINARY";

function hook(...args) {
	return new Promise((resolve) => {
		const options = { timeout: 5_000, killSignal: "SIGKILL" };
		execFile(binary, ["hook", "opencode", ...args], options, (error, stdout) => resolve(error ? "" : stdout));
	});
}

// The only export, since OpenCode runs each one as a plugin.
export const Raptorpack = async ({ client }) => {
	if (!process.env.REX_BLOCK) return {};
	let checking = false;

	async function deliver(path) {
		const text = JSON.parse((await hook()) || "null");
		if (!text) return;
		// Without these, OpenCode takes its default agent, which may edit files
		// where the user's, such as plan, may not.
		const { data: messages } = await client.session.messages({ path });
		const { agent, model } = messages.findLast(({ info }) => info.role === "user").info;
		// prompt() would answer after the whole turn, too late to confirm.
		const { error } = await client.session.promptAsync({
			path,
			body: { agent, model, variant: model?.variant, parts: [{ type: "text", text: text.text }] },
		});
		if (!error) await hook("done", text.id);
	}

	return {
		event: async ({ event }) => {
			if (event.type !== "session.idle") return;
			try {
				const path = { id: event.properties.sessionID };
				const { data: session } = await client.session.get({ path });
				if (!session || session.parentID || checking) return;
				checking = true;
				try {
					await deliver(path);
				} finally {
					checking = false;
				}
			} catch {
				// Not confirmed, so the text is offered again.
			}
		},
	};
};
