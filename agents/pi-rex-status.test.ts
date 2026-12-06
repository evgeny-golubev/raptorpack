// Run: node --experimental-strip-types agents/pi-rex-status.test.ts
import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { existsSync, mkdtempSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import extension from "./pi-rex-status.ts";

const ESC = "\x1b";
const status = (state: string) => `${ESC}]7501;state=${state}:app=pi${ESC}\\`;
const b64 = (s: string) => Buffer.from(s).toString("base64");

const tmp = mkdtempSync(join(tmpdir(), "pi-rex-status-"));
try {
	process.env.PI_CODING_AGENT_DIR = tmp;
	process.env.OSC7577_TOKEN = "test-token";

	const handlers = new Map<string, (event: unknown, ctx: unknown) => Promise<void>>();
	const pi = {
		on: (event: string, handler: (event: unknown, ctx: unknown) => Promise<void>) => handlers.set(event, handler),
		getThinkingLevel: () => "medium",
	};
	const writes: string[] = [];
	extension(pi as any, (data) => writes.push(data));

	const sessionFile = "/sessions/one.jsonl";
	const ctx = {
		cwd: "/work",
		model: { id: "m1", provider: "p", name: "Model One", contextWindow: 1000 },
		sessionManager: { getSessionFile: () => sessionFile },
	};
	const stateFile = join(tmp, "state", "rex", `${process.pid}.json`);
	const readState = () => JSON.parse(readFileSync(stateFile, "utf8"));
	const statusWrites = () => writes.filter((w) => w.startsWith(`${ESC}]7501;`));
	const fire = (event: string) => handlers.get(event)!({}, ctx);

	await fire("session_start");
	assert.deepEqual(statusWrites(), [], "session_start reports no status");
	const resume = writes.find((w) => w.startsWith(`${ESC}]7577;`));
	assert.ok(resume, "OSC 7577 report written");
	const m = resume.match(/^\x1b\]7577;(.*):mac=([0-9a-f]+)\x1b\\$/);
	assert.ok(m, "OSC 7577 report is well formed");
	const [, body, mac] = m;
	assert.match(body, new RegExp(`^pid=${process.pid}:time=\\d+:`));
	assert.ok(body.includes(`:argv=${["pi", "--session", sessionFile].map(b64).join(",")}:`));
	assert.ok(body.endsWith(`:cwd=${b64("/work")}`));
	assert.equal(mac, createHash("sha256").update(`${body}:test-token`).digest("hex"));
	assert.equal(readState().sessionFile, sessionFile);
	assert.equal(readState().thinkingLevel, "medium");
	assert.equal(readState().working, false);

	await fire("agent_start");
	assert.deepEqual(statusWrites(), [status("working")]);
	assert.equal(readState().working, true);

	await fire("turn_end");
	assert.deepEqual(statusWrites(), [status("working")], "turn_end reports no status");

	await fire("agent_end");
	assert.deepEqual(statusWrites(), [status("working"), status("idle")]);
	assert.equal(readState().working, false);

	await fire("session_shutdown");
	assert.deepEqual(statusWrites(), [status("working"), status("idle"), status("done")]);
	assert.equal(existsSync(stateFile), false, "state file removed on shutdown");

	const failing = new Map<string, (event: unknown, ctx: unknown) => Promise<void>>();
	extension({ ...pi, on: (e: string, h: any) => failing.set(e, h) } as any, () => {
		throw new Error("no tty");
	});
	await failing.get("agent_start")!({}, ctx);
	assert.equal(readState().working, true, "a failed terminal write still saves the state file");
	await failing.get("session_shutdown")!({}, ctx);
	assert.equal(existsSync(stateFile), false, "a failed terminal write still removes the state file");

	console.log("pi-rex-status: ok");
} finally {
	rmSync(tmp, { recursive: true, force: true });
}
