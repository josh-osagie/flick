import { spawn, spawnSync } from "node:child_process";
import path from "node:path";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(__dirname, "..");

const RESET = "\x1b[0m";
const DIM = "\x1b[2m";
const BOLD = "\x1b[1m";
const CYAN = "\x1b[36m";
const MAGENTA = "\x1b[35m";
const YELLOW = "\x1b[33m";
const RED = "\x1b[31m";

const SERVICES = [
  {
    id: "backend",
    flag: "--no-backend",
    script: "dev:backend",
    label: "[backend]",
    color: CYAN,
  },
  {
    id: "desktop",
    flag: "--no-desktop",
    script: "dev:desktop",
    label: "[desktop]",
    color: MAGENTA,
  },
  {
    id: "mobile",
    flag: "--no-mobile",
    script: "dev:mobile",
    label: "[mobile] ",
    color: YELLOW,
  },
];

function parseArgs(argv) {
  const disabled = new Set();

  for (const arg of argv) {
    if (arg === "--") {
      continue;
    }
    if (arg === "-h" || arg === "--help") {
      console.log(
        "Usage: pnpm dev [--no-backend] [--no-desktop] [--no-mobile]",
      );
      process.exit(0);
    }
    const matched = SERVICES.find((service) => service.flag === arg);
    if (!matched) {
      console.error(`${RED}Unknown option: ${arg}${RESET}`);
      console.error(
        "Usage: pnpm dev [--no-backend] [--no-desktop] [--no-mobile]",
      );
      process.exit(1);
    }
    disabled.add(matched.id);
  }

  const active = SERVICES.filter((service) => !disabled.has(service.id));
  if (active.length === 0) {
    console.error(`${RED}No services selected to run.${RESET}`);
    process.exit(1);
  }

  return active;
}

function formatPrefix(service) {
  return `${service.color}${service.label}${RESET}`;
}

function attachPrefixedStream(stream, prefix, target) {
  if (!stream) {
    return;
  }

  let buffer = "";

  stream.on("data", (chunk) => {
    buffer += chunk.toString("utf8");
    const lines = buffer.split("\n");
    buffer = lines.pop() ?? "";

    for (const rawLine of lines) {
      const line = rawLine.replace(/\r$/, "");
      target.write(`${prefix} ${line}\n`);
    }
  });

  stream.on("end", () => {
    if (buffer.length > 0) {
      const line = buffer.replace(/\r$/, "");
      target.write(`${prefix} ${line}\n`);
      buffer = "";
    }
  });
}

function terminateTree(child, force = false) {
  if (!child.pid || child.exitCode !== null || child.signalCode !== null) {
    return;
  }

  if (process.platform === "win32") {
    spawnSync("taskkill", ["/pid", String(child.pid), "/t", "/f"], {
      stdio: "ignore",
    });
    return;
  }

  const signal = force ? "SIGKILL" : "SIGTERM";
  try {
    process.kill(-child.pid, signal);
  } catch {
    try {
      child.kill(signal);
    } catch {
      // Process already exited.
    }
  }
}

const activeServices = parseArgs(process.argv.slice(2));
const running = new Map();
let shuttingDown = false;
let exitCode = 0;

const serviceList = activeServices
  .map((service) => `${service.color}${service.label.trim()}${RESET}`)
  .join(", ");

console.log(`${BOLD}Starting Flick dev services:${RESET} ${serviceList}`);
console.log(`${DIM}Press Ctrl+C to stop all services.${RESET}\n`);

function shutdown(signal) {
  if (shuttingDown) {
    return;
  }
  shuttingDown = true;

  process.stdout.write(
    `\n${DIM}Received ${signal}. Stopping all services...${RESET}\n`,
  );

  for (const child of running.values()) {
    terminateTree(child, false);
  }

  if (process.platform === "win32" || running.size === 0) {
    process.exit(0);
  }

  const forceTimer = setTimeout(() => {
    for (const child of running.values()) {
      terminateTree(child, true);
    }
    process.exit(0);
  }, 2000);
  forceTimer.unref();
}

process.on("SIGINT", () => shutdown("SIGINT"));
process.on("SIGTERM", () => shutdown("SIGTERM"));
if (process.platform !== "win32") {
  process.on("SIGHUP", () => shutdown("SIGHUP"));
}

const childEnv = {
  ...process.env,
  FORCE_COLOR: "1",
  FLICK_LOG_COLOR: "1",
};

for (const service of activeServices) {
  const prefix = formatPrefix(service);
  const child =
    process.platform === "win32"
      ? spawn("cmd.exe", ["/d", "/s", "/c", `pnpm ${service.script}`], {
          cwd: repoRoot,
          env: childEnv,
          stdio: ["ignore", "pipe", "pipe"],
        })
      : spawn("pnpm", [service.script], {
          cwd: repoRoot,
          env: childEnv,
          stdio: ["ignore", "pipe", "pipe"],
          detached: true,
        });

  running.set(service.id, child);
  attachPrefixedStream(child.stdout, prefix, process.stdout);
  attachPrefixedStream(child.stderr, prefix, process.stderr);

  child.on("error", (err) => {
    process.stderr.write(
      `${prefix} ${RED}Failed to start (${service.script}): ${err.message}${RESET}\n`,
    );
    running.delete(service.id);
    exitCode = 1;
    if (running.size === 0) {
      process.exit(exitCode);
    }
  });

  child.on("close", (code, signal) => {
    running.delete(service.id);

    if (!shuttingDown) {
      if (code && code !== 0) {
        exitCode = code;
        process.stderr.write(
          `${prefix} ${RED}exited with code ${code}${RESET}\n`,
        );
      } else if (signal) {
        process.stdout.write(
          `${prefix} ${DIM}stopped (${signal})${RESET}\n`,
        );
      } else {
        process.stdout.write(`${prefix} ${DIM}exited${RESET}\n`);
      }
    }

    if (running.size === 0) {
      process.exit(shuttingDown ? 0 : exitCode);
    }
  });
}
