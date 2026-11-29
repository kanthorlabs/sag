import test from "node:test";
import assert from "node:assert";
import register from "./sag-login.ts";

type SessionStartHandler = (event: unknown, ctx: unknown) => Promise<void>;

function loadHandler(): SessionStartHandler {
  const handlers: Record<string, SessionStartHandler> = {};
  register({ on: (name: string, h: SessionStartHandler) => { handlers[name] = h; } } as any);
  assert.ok(handlers["session_start"], "sag-login registers a session_start handler");
  return handlers["session_start"];
}

test("registers a session_start handler", () => {
  const handler = loadHandler();
  assert.strictEqual(typeof handler, "function");
});

test("session_start handler resolves without throwing", async () => {
  const handler = loadHandler();
  await assert.doesNotReject(() => handler({}, {}));
});

test("file has managed marker in line 1", async () => {
  const { readFileSync } = await import("node:fs");
  const { fileURLToPath } = await import("node:url");
  const { dirname, join } = await import("node:path");
  const dir = dirname(fileURLToPath(import.meta.url));
  const content = readFileSync(join(dir, "sag-login.ts"), "utf8");
  const firstLine = content.split("\n")[0].trimEnd();
  assert.strictEqual(firstLine, "// managed by sag agent setup");
});

test("uses spawn from child_process (not spawnSync)", async () => {
  const { readFileSync } = await import("node:fs");
  const { fileURLToPath } = await import("node:url");
  const { dirname, join } = await import("node:path");
  const dir = dirname(fileURLToPath(import.meta.url));
  const content = readFileSync(join(dir, "sag-login.ts"), "utf8");
  assert.ok(content.includes("spawn"), "file must use spawn");
  assert.ok(!content.includes("spawnSync"), "file must not use spawnSync");
});
