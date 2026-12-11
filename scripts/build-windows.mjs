import { cpSync, existsSync, mkdirSync, rmSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { spawnSync } from "node:child_process";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(__dirname, "..");
const desktopDir = path.join(repoRoot, "apps", "desktop");
const desktopDistDir = path.join(desktopDir, "dist");
const backendDir = path.join(desktopDir, "backend");
const embedDistDir = path.join(backendDir, "internal", "webui", "dist");
const binDir = path.join(backendDir, "bin");
const outExe = path.join(binDir, "flick.exe");

const guiSubsystem = process.argv.includes("--gui");

function run(command, args, cwd, extraEnv = {}) {
  const isWinBatch = process.platform === "win32" && command === "pnpm";
  const result = isWinBatch
    ? spawnSync([command, ...args].join(" "), {
        cwd,
        stdio: "inherit",
        shell: true,
        env: { ...process.env, ...extraEnv },
      })
    : spawnSync(command, args, {
        cwd,
        stdio: "inherit",
        shell: false,
        env: { ...process.env, ...extraEnv },
      });
  if (result.error) {
    throw result.error;
  }
  if (result.status !== 0) {
    process.exit(result.status ?? 1);
  }
}

try {
  console.log("[build:windows] Building @flick/desktop web UI...");
  run("pnpm", ["--filter", "@flick/desktop", "build"], repoRoot);

  if (!existsSync(path.join(desktopDistDir, "index.html"))) {
    throw new Error(`Expected built web UI at ${desktopDistDir}`);
  }

  console.log("[build:windows] Staging dist/ for Go //go:embed...");
  rmSync(embedDistDir, { recursive: true, force: true });
  cpSync(desktopDistDir, embedDistDir, { recursive: true });

  mkdirSync(binDir, { recursive: true });
  const ldflags = guiSubsystem ? "-s -w -H=windowsgui" : "-s -w";

  console.log(`[build:windows] Compiling ${outExe} (embedwebui, ldflags="${ldflags}")...`);
  run(
    "go",
    ["build", "-tags", "embedwebui", `-ldflags=${ldflags}`, "-o", outExe, "./cmd/flickd"],
    backendDir,
    { GOOS: "windows", GOARCH: "amd64" },
  );

  console.log(`[build:windows] Built ${outExe}`);
} finally {
  rmSync(embedDistDir, { recursive: true, force: true });
}
