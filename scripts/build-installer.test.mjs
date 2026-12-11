import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import path from "node:path";
import test from "node:test";

import {
  buildIsccArgs,
  defaultIssPath,
  findIscc,
  normalizeVersion,
  parseArgs,
  readRootPackageVersion,
  repoRoot,
} from "./build-installer.mjs";

test("parseArgs defaults to root package.json version", () => {
  const parsed = parseArgs([], {});
  assert.equal(parsed.skipBinary, false);
  assert.equal(parsed.version, readRootPackageVersion());
  assert.equal(parsed.isccPath, null);
});

test("parseArgs supports --skip-binary, --version, and --iscc flags", () => {
  const parsed = parseArgs(
    ["--skip-binary", "--version", "v1.2.3", "--iscc=C:\\Tools\\ISCC.exe"],
    {},
  );
  assert.equal(parsed.skipBinary, true);
  assert.equal(parsed.version, "1.2.3");
  assert.equal(parsed.isccPath, "C:\\Tools\\ISCC.exe");
});

test("parseArgs reads FLICK_VERSION and ISCC_PATH from env", () => {
  const parsed = parseArgs([], {
    FLICK_VERSION: "v2.0.0-beta.1",
    ISCC_PATH: "C:\\Inno\\ISCC.exe",
  });
  assert.equal(parsed.version, "2.0.0-beta.1");
  assert.equal(parsed.isccPath, "C:\\Inno\\ISCC.exe");
});

test("normalizeVersion strips leading v prefix only before digits", () => {
  assert.equal(normalizeVersion("v0.2.0"), "0.2.0");
  assert.equal(normalizeVersion("V1.0.0"), "1.0.0");
  assert.equal(normalizeVersion("0.2.0"), "0.2.0");
  assert.throws(() => normalizeVersion("   "));
});

test("findIscc prefers explicit path, then PATH, then standard install directories", () => {
  assert.equal(
    findIscc({
      explicitPath: "D:\\Custom\\ISCC.exe",
      exists: (p) => p === "D:\\Custom\\ISCC.exe",
      lookupOnPath: () => "C:\\Path\\ISCC.exe",
    }),
    "D:\\Custom\\ISCC.exe",
  );

  assert.equal(
    findIscc({
      exists: (p) => p === "C:\\Path\\ISCC.exe",
      lookupOnPath: () => "C:\\Path\\ISCC.exe",
    }),
    "C:\\Path\\ISCC.exe",
  );

  assert.equal(
    findIscc({
      env: {},
      exists: (p) => p === "C:\\Program Files (x86)\\Inno Setup 6\\ISCC.exe",
      lookupOnPath: () => null,
    }),
    "C:\\Program Files (x86)\\Inno Setup 6\\ISCC.exe",
  );
});

test("findIscc fails fast with winget/choco install hint when missing", () => {
  assert.throws(
    () =>
      findIscc({
        env: {},
        exists: () => false,
        lookupOnPath: () => null,
      }),
    /winget install JRSoftware\.InnoSetup/,
  );
});

test("buildIsccArgs formats preprocessor defines and script path", () => {
  const args = buildIsccArgs({
    version: "0.3.0",
    binaryPath: "C:\\repo\\flick.exe",
    outputDir: "C:\\repo\\bin",
    issPath: "C:\\repo\\flick.iss",
  });
  assert.deepEqual(args, [
    "/DAppVersion=0.3.0",
    "/DBinaryPath=C:\\repo\\flick.exe",
    "/DOutputDir=C:\\repo\\bin",
    "C:\\repo\\flick.iss",
  ]);
});

test("flick.iss stays aligned with Go mutex, autostart registry key, and Private-only firewall rules", () => {
  const iss = readFileSync(defaultIssPath, "utf8");
  const instanceGo = readFileSync(
    path.join(repoRoot, "apps", "desktop", "backend", "internal", "instance", "instance.go"),
    "utf8",
  );
  const autoStartGo = readFileSync(
    path.join(repoRoot, "apps", "desktop", "backend", "internal", "tray", "autostart_windows.go"),
    "utf8",
  );

  const mutexMatch = instanceGo.match(/LockName\s*=\s*`([^`]+)`/);
  assert.ok(mutexMatch, "expected LockName in instance.go");
  assert.ok(
    iss.includes(`#define AppMutexName "${mutexMatch[1]}"`),
    `flick.iss AppMutexName must match instance.LockName (${mutexMatch[1]})`,
  );

  const regPathMatch = autoStartGo.match(/autoStartRegistryPath\s*=\s*`([^`]+)`/);
  const regNameMatch = autoStartGo.match(/autoStartValueName\s*=\s*"([^"]+)"/);
  assert.ok(regPathMatch && regNameMatch, "expected autostart registry constants in autostart_windows.go");
  assert.ok(iss.includes(`#define AutoStartSubKey "${regPathMatch[1]}"`));
  assert.ok(iss.includes(`#define AutoStartValueName "${regNameMatch[1]}"`));
  assert.ok(iss.includes('ValueData: """{app}\\{#AppExeName}"" --background"'));

  // Private-only inbound firewall rules for TCP & UDP 41731
  assert.ok(iss.includes("protocol=TCP localport=41731"));
  assert.ok(iss.includes("protocol=UDP localport=41731"));
  assert.ok(iss.includes("profile=private"));
  assert.ok(!/profile=[^\s"]*public/i.test(iss), "firewall rules must never open Public profile");

  // Uninstall cleanup and safe non-elevated launch
  assert.ok(iss.includes("RunOnceId: \"RemoveFlickFirewallTCP\""));
  assert.ok(iss.includes("RunOnceId: \"RemoveFlickFirewallUDP\""));
  assert.ok(iss.includes("RegDeleteValue(HKCU, '{#AutoStartSubKey}', '{#AutoStartValueName}')"));
  assert.ok(iss.includes("nowait postinstall skipifsilent runasoriginaluser"));
  assert.ok(iss.includes("OutputBaseFilename=Flick-Setup"));
});
