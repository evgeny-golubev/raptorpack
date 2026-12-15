// Run: node --test assets/hooks/hooks.test.mjs
// The files are plain JavaScript in spite of their names, which Pi and OpenCode
// ask for, so a copy named .mjs runs without a flag for TypeScript.
import assert from "node:assert/strict";
import { chmodSync, existsSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { after, beforeEach, mock, test } from "node:test";
import { setTimeout as sleep } from "node:timers/promises";
import { pathToFileURL } from "node:url";

const folder = mkdtempSync(join(tmpdir(), "raptorpack-hooks-"));
after(() => rmSync(folder, { recursive: true, force: true }));
const binary = join(folder, `it's "my" $HOME \\ & binary`);
const calls = join(folder, "calls");
const answer = join(folder, "answer");
const gate = join(folder, "gate");

// Answers with the file's text once, and waits while the gate is there.
writeFileSync(binary, `#!/bin/sh
cd '${folder}' || exit 1
echo "$*" >> calls
while [ -e gate ]; do sleep 0.01; done
[ "$3" = done ] && exit
[ -e answer ] && cat answer && rm answer
exit 0
`);
chmodSync(binary, 0o700);

async function load(name, path = binary) {
	const source = readFileSync(new URL(name, import.meta.url), "utf8");
	const copy = join(folder, `${name}-${path === binary}.mjs`);
	writeFileSync(copy, source.replace('"RAPTORPACK_BINARY"', () => JSON.stringify(path)));
	return import(pathToFileURL(copy));
}

const called = () => (existsSync(calls) ? readFileSync(calls, "utf8").trim().split("\n") : []);
const waits = (id, text) => writeFileSync(answer, JSON.stringify({ id, text }) + "\n");

async function until(ok) {
	for (const end = Date.now() + 5_000; !ok(); await sleep(5)) {
		if (Date.now() > end) assert.fail(`not in time; calls: ${called()}`);
	}
}

// Long enough for a call that must not come.
const quiet = () => sleep(100);

beforeEach(() => {
	for (const file of [calls, answer, gate]) rmSync(file, { force: true });
	process.env.REX_BLOCK = "b";
});

async function startPi(t, { path, send = () => {} } = {}) {
	mock.timers.enable({ apis: ["setInterval"] });
	t.after(() => mock.timers.reset());
	const handlers = new Map();
	const sent = [];
	const { default: extension } = await load("pi-raptorpack.ts", path);
	extension({
		on: (event, handler) => handlers.set(event, handler),
		sendUserMessage(...args) {
			sent.push(args);
			send();
		},
	});
	const fire = (event) => assert.equal(handlers.get(event)({ type: event }, {}), undefined, "Pi would wait");
	if (handlers.size) fire("session_start");
	return { handlers, sent, fire };
}

const steer = { deliverAs: "steer" };

for (const event of ["agent_start", "tool_execution_end", "turn_end", "agent_end"]) {
	test(`Pi gets a text on ${event}`, async (t) => {
		const pi = await startPi(t);
		waits("7", 'two\n"lines"');
		pi.fire(event);
		await until(() => called().length === 2);
		assert.deepEqual(pi.sent, [['two\n"lines"', steer]]);
		assert.deepEqual(called(), ["hook pi", "hook pi done 7"]);
	});
}

test("Pi asks every 5 seconds while idle, until it shuts down", async (t) => {
	const pi = await startPi(t);
	mock.timers.tick(4_999);
	await quiet();
	assert.deepEqual(called(), []);

	waits("1", "hello");
	mock.timers.tick(1);
	await until(() => called().length === 2);
	assert.deepEqual(pi.sent, [["hello", steer]]);

	await quiet();
	pi.fire("agent_start");
	await until(() => called().length === 3);
	await quiet();
	mock.timers.tick(20_000);
	await quiet();
	assert.equal(called().length, 3, "asked while working");

	pi.fire("agent_end");
	await until(() => called().length === 4);
	await quiet();
	pi.fire("session_shutdown");
	mock.timers.tick(20_000);
	await quiet();
	assert.equal(called().length, 4, "asked after the shutdown");
});

test("Pi has one call at a time", async (t) => {
	const pi = await startPi(t);
	writeFileSync(gate, "");
	pi.fire("turn_end");
	pi.fire("agent_end");
	mock.timers.tick(5_000);
	await until(() => called().length === 1);
	await quiet();
	assert.deepEqual(called(), ["hook pi"]);
	rmSync(gate);
	await quiet(); // or the call would take the next test's text
});

test("Pi gets nothing after a shutdown during the call", async (t) => {
	const pi = await startPi(t);
	writeFileSync(gate, "");
	waits("1", "late");
	pi.fire("turn_end");
	await until(() => called().length === 1);
	pi.fire("session_shutdown");
	rmSync(gate);
	await quiet();
	assert.deepEqual(pi.sent, []);
	assert.deepEqual(called(), ["hook pi"]);
});

test("Pi doesn't ask while it compacts", async (t) => {
	const pi = await startPi(t);
	pi.fire("session_before_compact");
	waits("1", "hello");
	pi.fire("agent_end");
	await quiet();
	assert.deepEqual(called(), []);

	pi.fire("session_compact");
	mock.timers.tick(5_000);
	await until(() => called().length === 2);
	assert.deepEqual(pi.sent, [["hello", steer]]);
});

test("Pi gets nothing when it starts to compact during the call", async (t) => {
	const pi = await startPi(t);
	writeFileSync(gate, "");
	waits("1", "late");
	pi.fire("turn_end");
	await until(() => called().length === 1);
	pi.fire("session_before_compact");
	rmSync(gate);
	await quiet();
	assert.deepEqual(pi.sent, []);
	assert.deepEqual(called(), ["hook pi"]);
});

test("a text that Pi refuses isn't confirmed", async (t) => {
	const pi = await startPi(t, {
		send: () => {
			throw new Error("stale");
		},
	});
	waits("1", "hello");
	pi.fire("turn_end");
	await until(() => pi.sent.length === 1);
	await quiet();
	assert.deepEqual(called(), ["hook pi"]);
	pi.fire("turn_end");
	await until(() => called().length === 2);
});

test("Pi without a text, a readable answer or the binary", async (t) => {
	const pi = await startPi(t);
	pi.fire("turn_end");
	await until(() => called().length === 1);
	await quiet();
	writeFileSync(answer, "oops");
	pi.fire("turn_end");
	await until(() => called().length === 2);
	await quiet();
	assert.deepEqual(pi.sent, []);
	mock.timers.reset();

	const gone = await startPi(t, { path: join(folder, "gone") });
	gone.fire("turn_end");
	await quiet();
	assert.deepEqual(gone.sent, []);
});

test("Pi outside Rex", async (t) => {
	delete process.env.REX_BLOCK;
	const pi = await startPi(t);
	assert.equal(pi.handlers.size, 0);
});

const path = { id: "s" };
const model = { providerID: "p", modelID: "m", variant: "high" };
const messages = [
	{ info: { role: "user", agent: "build", model: {} } },
	{ info: { role: "user", agent: "plan", model } },
	{ info: { role: "assistant" } },
];

async function startOpenCode({ session = { id: "s" }, prompt = async () => ({}), path: at } = {}) {
	const prompts = [];
	const module = await load("opencode-raptorpack.ts", at);
	assert.deepEqual(Object.keys(module), ["Raptorpack"]);
	const hooks = await module.Raptorpack({
		client: {
			session: {
				get: async (options) => {
					assert.deepEqual(options, { path });
					return { data: session };
				},
				messages: async (options) => {
					assert.deepEqual(options, { path });
					return { data: messages };
				},
				promptAsync: async (options) => {
					prompts.push(options);
					return prompt();
				},
			},
		},
	});
	const fire = (type) => hooks.event({ event: { type, properties: { sessionID: "s" } } });
	return { hooks, prompts, fire };
}

test("OpenCode gets a text when its session is idle", async () => {
	const host = await startOpenCode();
	waits("7", "hello");
	await host.fire("session.updated");
	assert.deepEqual(called(), []);
	await host.fire("session.idle");
	const body = { agent: "plan", model, variant: "high", parts: [{ type: "text", text: "hello" }] };
	assert.deepEqual(host.prompts, [{ path, body }]);
	assert.deepEqual(called(), ["hook opencode", "hook opencode done 7"]);
});

test("OpenCode's subagents and unknown sessions take no text", async () => {
	for (const session of [{ id: "s", parentID: "p" }, null]) {
		await (await startOpenCode({ session })).fire("session.idle");
	}
	assert.deepEqual(called(), []);
});

test("a text that OpenCode refuses isn't confirmed", async () => {
	const refusals = [
		async () => ({ error: { name: "BadRequest" } }),
		async () => {
			throw new Error("no server");
		},
	];
	for (const prompt of refusals) {
		rmSync(calls, { force: true });
		const host = await startOpenCode({ prompt });
		waits("1", "hello");
		await host.fire("session.idle");
		assert.equal(host.prompts.length, 1);
		assert.deepEqual(called(), ["hook opencode"]);
		await host.fire("session.idle");
		assert.equal(called().length, 2, "never asks again");
	}
});

test("OpenCode has one call at a time", async () => {
	const host = await startOpenCode();
	writeFileSync(gate, "");
	const first = host.fire("session.idle");
	await until(() => called().length === 1);
	await host.fire("session.idle");
	rmSync(gate);
	await first;
	assert.deepEqual(called(), ["hook opencode"]);
});

test("OpenCode without a text, the binary or Rex", async () => {
	const host = await startOpenCode();
	await host.fire("session.idle");
	const gone = await startOpenCode({ path: join(folder, "gone") });
	await gone.fire("session.idle");
	assert.deepEqual([...host.prompts, ...gone.prompts], []);

	delete process.env.REX_BLOCK;
	assert.deepEqual((await startOpenCode()).hooks, {});
});
