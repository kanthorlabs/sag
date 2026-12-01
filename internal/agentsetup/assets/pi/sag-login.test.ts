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

test("session_start handler runs the refresh command and resolves on failure", async () => {
  const { mkdtempSync, writeFileSync, readFileSync, chmodSync } = await import("node:fs");
  const { tmpdir } = await import("node:os");
  const { join } = await import("node:path");
  const dir = mkdtempSync(join(tmpdir(), "sag-login-"));
  const marker = join(dir, "args");
  const stub = join(dir, "sag");
  writeFileSync(stub, `#!/bin/sh\nprintf '%s ' "$@" > "${marker}"\nexit 3\n`);
  chmodSync(stub, 0o755);
  const oldPath = process.env.PATH;
  process.env.PATH = dir;
  try {
    const handler = loadHandler();
    await assert.doesNotReject(() => handler({}, {}));
  } finally {
    process.env.PATH = oldPath;
  }
  assert.strictEqual(readFileSync(marker, "utf8").trim(), "credential refresh --expired --quiet");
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

test("refreshEnv keeps the environment when no config dir is set", async () => {
  const { refreshEnv } = await import("./sag-login.ts");
  const base = { PATH: "/bin", HOME: "/home/u" };
  assert.strictEqual(refreshEnv("", base), base);
});

test("refreshEnv sets SAG_CONFIG_DIR for an instance config dir", async () => {
  const { refreshEnv } = await import("./sag-login.ts");
  const base = { PATH: "/bin" };
  const env = refreshEnv("/cfg/sag-e2e", base);
  assert.strictEqual(env.SAG_CONFIG_DIR, "/cfg/sag-e2e");
  assert.strictEqual(env.PATH, "/bin");
  assert.strictEqual((base as Record<string, string>).SAG_CONFIG_DIR, undefined);
});

test("session_start child gets SAG_CONFIG_DIR only from configDir", async () => {
  const { mkdtempSync, writeFileSync, readFileSync, chmodSync } = await import("node:fs");
  const { tmpdir } = await import("node:os");
  const { join } = await import("node:path");
  const dir = mkdtempSync(join(tmpdir(), "sag-login-env-"));
  const marker = join(dir, "env");
  const stub = join(dir, "sag");
  writeFileSync(stub, `#!/bin/sh\nprintf '%s' "\${SAG_CONFIG_DIR-unset}" > "${marker}"\n`);
  chmodSync(stub, 0o755);
  const oldPath = process.env.PATH;
  const oldCfg = process.env.SAG_CONFIG_DIR;
  process.env.PATH = dir;
  delete process.env.SAG_CONFIG_DIR;
  try {
    await loadHandler()({}, {});
  } finally {
    process.env.PATH = oldPath;
    if (oldCfg !== undefined) process.env.SAG_CONFIG_DIR = oldCfg;
  }
  assert.strictEqual(readFileSync(marker, "utf8"), "unset");
});

test("session_start child gets SAG_CONFIG_DIR from a rendered configDir", async () => {
  const { mkdtempSync, writeFileSync, readFileSync, chmodSync } = await import("node:fs");
  const { tmpdir } = await import("node:os");
  const { join, dirname } = await import("node:path");
  const { fileURLToPath, pathToFileURL } = await import("node:url");
  const here = dirname(fileURLToPath(import.meta.url));
  const source = readFileSync(join(here, "sag-login.ts"), "utf8");
  const line = 'const configDir = "";';
  assert.ok(source.includes(line), "template has the configDir line that agent setup replaces");
  const dir = mkdtempSync(join(tmpdir(), "sag-login-rendered-"));
  const rendered = join(dir, "sag-e2e-login.ts");
  writeFileSync(rendered, source.replace(line, `const configDir = ${JSON.stringify("/cfg/sag-e2e")};`));
  const marker = join(dir, "env");
  const stub = join(dir, "sag");
  writeFileSync(stub, `#!/bin/sh\nprintf '%s' "\${SAG_CONFIG_DIR-unset}" > "${marker}"\n`);
  chmodSync(stub, 0o755);
  const mod = await import(pathToFileURL(rendered).href);
  const handlers: Record<string, SessionStartHandler> = {};
  mod.default({ on: (name: string, h: SessionStartHandler) => { handlers[name] = h; } } as any);
  const oldPath = process.env.PATH;
  process.env.PATH = dir;
  try {
    await handlers["session_start"]({}, {});
  } finally {
    process.env.PATH = oldPath;
  }
  assert.strictEqual(readFileSync(marker, "utf8"), "/cfg/sag-e2e");
});
