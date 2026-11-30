// managed by sag agent setup
import { spawn } from "child_process";
import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";

export default function (pi: ExtensionAPI) {
  pi.on("session_start", async () => {
    await new Promise<void>((resolve) => {
      const child = spawn("sag", ["credential", "refresh", "--expired", "--quiet"], {
        stdio: ["ignore", "ignore", "inherit"],
      });
      child.on("close", () => resolve());
      child.on("error", () => resolve());
    });
  });
}
