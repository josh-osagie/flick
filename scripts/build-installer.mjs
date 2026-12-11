import { existsSync, readFileSync, statSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { spawnSync } from "node:child_process";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
export const repoRoot = path.resolve(__dirname, "..");
export const backendBinDir = path.join(repoRoot, "apps", "desktop", "backend", "bin");
export const defaultBinaryPath = path.join(backendBinDir, "flick.exe");
export const defaultIssPath = path.join(repoRoot, "apps", "desktop", "installer", "flick.iss");
export const defaultInstallerPath = path.join(backendBinDir, "Flick-Setup.exe");

export function readRootPackageVersion(rootDir = repoRoot) {
  const pkgPath = path.join(rootDir, "package.json");
  const pkg = JSON.parse(readFileSync(pkgPath, "utf8"));
  if (!pkg.version || typeof pkg.version !== "string") {
    throw new Error(`Missing "version" field in ${pkgPath}`);
  }
  return pkg.version.trim();
}

export function normalizeVersion(raw) {
  const trimmed = String(raw ?? "").trim();
  if (!trimmed) {
    throw new Error("Installer version must not be empty");
  }
  return trimmed.replace(/^v(?=\d)/i, "");
}

export function parseArgs(argv, env = process.env, rootDir = repoRoot) {
  let skipBinary = false;
  let version = env.FLICK_VERSION?.trim() || "";
  let siteUrl = env.FLICK_SITE_URL?.trim() || "";
  let isccPath = env.ISCC_PATH?.trim() || "";

  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i];
    if (arg === "--skip-binary") {
      skipBinary = true;
    } else if (arg === "--version") {
      const next = argv[i + 1];
      if (!next || next.startsWith("--")) {
        throw new Error("Missing value for --version");
      }
      version = next;
      i += 1;
    } else if (arg.startsWith("--version=")) {
      version = arg.slice("--version=".length);
    } else if (arg === "--iscc") {
      const next = argv[i + 1];
      if (!next || next.startsWith("--")) {
        throw new Error("Missing value for --iscc");
      }
      isccPath = next;
      i += 1;
    } else if (arg.startsWith("--iscc=")) {
      isccPath = arg.slice("--iscc=".length);
    } else if (arg === "--site-url") {
      const next = argv[i + 1];
      if (!next || next.startsWith("--")) {
        throw new Error("Missing value for --site-url");
      }
      siteUrl = next;
      i += 1;
    } else if (arg.startsWith("--site-url=")) {
      siteUrl = arg.slice("--site-url=".length);
    } else {
      throw new Error(`Unknown argument: ${arg}`);
    }
  }

  return {
    skipBinary,
    version: normalizeVersion(version || readRootPackageVersion(rootDir)),
    siteUrl: siteUrl ? siteUrl.replace(/\/+$/, "") : null,
    isccPath: isccPath || null,
  };
}

export function getStandardIsccPaths(env = process.env) {
  const candidates = [
    "C:\\Program Files (x86)\\Inno Setup 6\\ISCC.exe",
    "C:\\Program Files\\Inno Setup 6\\ISCC.exe",
  ];
  if (env.LOCALAPPDATA) {
    candidates.push(path.join(env.LOCALAPPDATA, "Programs", "Inno Setup 6", "ISCC.exe"));
  }
  return candidates;
}

export function findIscc({
  explicitPath = null,
  env = process.env,
  exists = existsSync,
  lookupOnPath = lookupIsccOnPath,
} = {}) {
  if (explicitPath) {
    if (!exists(explicitPath)) {
      throw new Error(`Specified ISCC.exe not found at: ${explicitPath}`);
    }
    return explicitPath;
  }

  const fromPath = lookupOnPath();
  if (fromPath && exists(fromPath)) {
    return fromPath;
  }

  for (const candidate of getStandardIsccPaths(env)) {
    if (exists(candidate)) {
      return candidate;
    }
  }

  throw new Error(
    [
      "Inno Setup 6 compiler (ISCC.exe) was not found.",
      "Install it locally with:",
      "  winget install JRSoftware.InnoSetup",
      "  # or: choco install innosetup",
      "On GitHub Actions, windows-latest includes Inno Setup 6 (or install via choco install innosetup).",
      "You can also pass --iscc <path> or set ISCC_PATH.",
    ].join("\n"),
  );
}

function lookupIsccOnPath() {
  const cmd = process.platform === "win32" ? "where.exe" : "which";
  const result = spawnSync(cmd, ["iscc"], { encoding: "utf8", stdio: ["ignore", "pipe", "ignore"] });
  if (result.status !== 0 || !result.stdout) {
    return null;
  }
  const firstLine = result.stdout
    .split(/\r?\n/)
    .map((line) => line.trim())
    .find(Boolean);
  return firstLine || null;
}

function runCommand(command, args, cwd) {
  const result = spawnSync(command, args, {
    cwd,
    stdio: "inherit",
    shell: false,
  });
  if (result.error) {
    throw result.error;
  }
  if (result.status !== 0) {
    process.exit(result.status ?? 1);
  }
}

export function buildIsccArgs({
  version,
  siteUrl = null,
  binaryPath = defaultBinaryPath,
  outputDir = backendBinDir,
  issPath = defaultIssPath,
}) {
  const args = [
    `/DAppVersion=${version}`,
    `/DBinaryPath=${binaryPath}`,
    `/DOutputDir=${outputDir}`,
  ];
  if (siteUrl) {
    args.push(`/DAppURL=${siteUrl}`);
  }
  args.push(issPath);
  return args;
}

function main() {
  const options = parseArgs(process.argv.slice(2));
  const iscc = findIscc({ explicitPath: options.isccPath });

  if (options.skipBinary) {
    if (!existsSync(defaultBinaryPath)) {
      throw new Error(
        `--skip-binary was passed, but ${defaultBinaryPath} does not exist. Run "pnpm build:windows" first or omit --skip-binary.`,
      );
    }
    console.log(`[build:installer] Using existing binary ${defaultBinaryPath}`);
  } else {
    console.log("[build:installer] Building flick.exe via build-windows.mjs...");
    runCommand(process.execPath, [path.join(__dirname, "build-windows.mjs")], repoRoot);
  }

  if (!existsSync(defaultBinaryPath)) {
    throw new Error(`Expected compiled binary at ${defaultBinaryPath}`);
  }

  const isccArgs = buildIsccArgs({
    version: options.version,
    siteUrl: options.siteUrl,
    binaryPath: defaultBinaryPath,
    outputDir: backendBinDir,
    issPath: defaultIssPath,
  });

  console.log(`[build:installer] Compiling Flick-Setup.exe (version ${options.version}) with ${iscc}...`);
  runCommand(iscc, isccArgs, repoRoot);

  if (!existsSync(defaultInstallerPath)) {
    throw new Error(`Expected installer output at ${defaultInstallerPath}`);
  }

  const sizeMB = (statSync(defaultInstallerPath).size / (1024 * 1024)).toFixed(2);
  console.log(`[build:installer] Built ${defaultInstallerPath} (${sizeMB} MB)`);
}

const isEntrypoint =
  process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url);

if (isEntrypoint) {
  try {
    main();
  } catch (err) {
    console.error(`[build:installer] ${err instanceof Error ? err.message : String(err)}`);
    process.exit(1);
  }
}
