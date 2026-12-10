import { spawn, spawnSync } from "node:child_process";
import { existsSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const backendDir = path.resolve(__dirname, "..", "backend");
const repoRoot = path.resolve(__dirname, "..", "..", "..");
const defaultDevLogDir = path.join(repoRoot, "logs");

function resolveGoBinary() {
  const probe = spawnSync("go", ["version"], { stdio: "ignore" });
  if (probe.status === 0) {
    return "go";
  }

  const candidates =
    process.platform === "win32"
      ? [
          path.join(process.env.ProgramFiles ?? "C:\\Program Files", "Go", "bin", "go.exe"),
          path.join(process.env.LOCALAPPDATA ?? "", "Programs", "Go", "bin", "go.exe"),
        ]
      : ["/usr/local/go/bin/go", "/opt/homebrew/bin/go"];

  for (const candidate of candidates) {
    if (candidate && existsSync(candidate)) {
      return candidate;
    }
  }

  console.error(
    "Could not find the `go` binary on PATH or in standard install locations. Install Go 1.24+ or restart your terminal.",
  );
  process.exit(1);
}

const goBin = resolveGoBinary();
const child = spawn(goBin, ["run", "./cmd/flickd"], {
  cwd: backendDir,
  stdio: "inherit",
  env: {
    ...process.env,
    FLICK_LOG_DIR: process.env.FLICK_LOG_DIR || defaultDevLogDir,
  },
});

child.on("exit", (code, signal) => {
  if (signal) {
    process.kill(process.pid, signal);
    return;
  }
  process.exit(code ?? 0);
});
