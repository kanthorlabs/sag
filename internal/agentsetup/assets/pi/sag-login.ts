// managed by sag agent setup
import { spawn } from "child_process";
import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";

const configDir = "";

export function refreshEnv(dir: string, base: NodeJS.ProcessEnv): NodeJS.ProcessEnv {
  if (dir === "") {
    return base;
  }
  return { ...base, SAG_CONFIG_DIR: dir };
}

export default function (pi: ExtensionAPI) {
  pi.on("session_start", async () => {
    await new Promise<void>((resolve) => {
      const child = spawn("sag", ["dependency", "refresh", "--expired", "--quiet"], {
        stdio: ["ignore", "ignore", "inherit"],
        env: refreshEnv(configDir, process.env),
      });
      child.on("close", () => resolve());
      child.on("error", () => resolve());
    });
  });
}
