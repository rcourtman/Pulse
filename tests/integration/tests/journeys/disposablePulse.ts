/**
 * Pulse servers a journey owns outright, each in a throwaway container of the
 * image under test. The shared lane server cannot be restarted, replaced or
 * updated without disturbing the other journeys.
 */
import { execFileSync } from "node:child_process";
import { createHash, randomBytes } from "node:crypto";
import fs from "node:fs";
import http from "node:http";
import type { AddressInfo } from "node:net";
import os from "node:os";
import path from "node:path";
import { expect, type Page } from "@playwright/test";
import { E2E_CREDENTIALS, login } from "../helpers";

const IMAGE = process.env.PULSE_E2E_SERVER_IMAGE?.trim() || "pulse:test";
const RELEASE_KEY = /ssh-ed25519 AAAA[A-Za-z0-9+/]{64} pulse-installer/;
/** The name these servers use to reach the test process. */
export const TEST_HOST = "host.docker.internal";

const run = (command: string, ...args: string[]): string =>
  execFileSync(command, args, { encoding: "utf8", stdio: "pipe" }).trim();

/** A port that stays the same across restarts, unlike one Docker assigns. */
async function freePort(): Promise<number> {
  const probe = http.createServer();
  await new Promise<void>((resolve) => probe.listen(0, "127.0.0.1", resolve));
  const { port } = probe.address() as AddressInfo;
  await new Promise((resolve) => probe.close(resolve));
  return port;
}

/** The next version that is written with the same number of characters. */
export function nextVersion(version: string): string {
  const [core, ...prerelease] = version.split("-");
  const parts = core.split(".").map(Number);
  for (let index = parts.length - 1; index >= 0; index -= 1) {
    const raised = parts[index] + 1;
    if (String(raised).length !== String(parts[index]).length) continue;
    parts[index] = raised;
    return [parts.join("."), ...prerelease].join("-");
  }
  throw new Error(`No same-length successor for ${version}`);
}

function replaceSameLength(data: Buffer, from: string, to: string): void {
  if (from.length !== to.length) {
    throw new Error(`Replacement changes length: ${from} -> ${to}`);
  }
  let count = 0;
  for (let at = data.indexOf(from); at >= 0; at = data.indexOf(from, at + 1)) {
    data.write(to, at, "latin1");
    count += 1;
  }
  if (!count) throw new Error(`${from} is not in the server binary`);
}

type Container = { name: string; url: string; remove: () => void };

/** Creates, but does not start, a container that runs Pulse from `installDir`. */
async function createContainer(
  installDir: string,
  binary: string,
  dataDir: string,
  environment: string[],
  prepare = "true",
): Promise<Container> {
  const name = `pulse-journey-${randomBytes(6).toString("hex")}`;
  const port = await freePort();
  run(
    "docker",
    "create",
    ...["--name", name, "--restart", "always", "--cgroupns", "private"],
    ...["--add-host", `${TEST_HOST}:host-gateway`, "-p", `127.0.0.1:${port}:7655`],
    ...[`PULSE_DATA_DIR=${dataDir}`, "PULSE_TELEMETRY=false", ...environment].flatMap(
      (entry) => ["-e", entry],
    ),
    ...["--entrypoint", "sh", IMAGE, "-c"],
    `${prepare} && chown -R pulse:pulse ${installDir} ${dataDir} && exec su-exec pulse ${installDir}/${binary}`,
  );
  return {
    name,
    url: `http://127.0.0.1:${port}`,
    remove: () => run("docker", "rm", "--force", "--volumes", name),
  };
}

function writeFile(file: string, data: string | Buffer, mode = 0o644): void {
  fs.mkdirSync(path.dirname(file), { recursive: true });
  fs.writeFileSync(file, data, { mode });
}

/** Puts a directory tree into the container, starting at its root. */
const copyInto = (container: Container, directory: string) =>
  run("docker", "cp", `${directory}/.`, `${container.name}:/`);

const temporaryDirectory = () =>
  fs.mkdtempSync(path.join(os.tmpdir(), "pulse-journey-"));

export async function runningVersion(page: Page): Promise<string | undefined> {
  const response = await page.request.get("/api/version").catch(() => undefined);
  return response?.ok() ? (await response.json()).version : undefined;
}

/** Creates the first account on a new server and signs in through the UI. */
export async function setUpAndSignIn(page: Page): Promise<void> {
  await expect
    .poll(() => runningVersion(page), { timeout: 30_000 })
    .not.toBeUndefined();
  const setup = await page.request.post("/api/security/quick-setup", {
    headers: { "X-Setup-Token": E2E_CREDENTIALS.bootstrapToken },
    data: {
      username: E2E_CREDENTIALS.username,
      password: E2E_CREDENTIALS.password,
      apiToken: randomBytes(24).toString("hex"),
      force: false,
      setupToken: E2E_CREDENTIALS.bootstrapToken,
    },
  });
  expect(setup.ok(), await setup.text()).toBe(true);
  await login(page);
}

export type DisposablePulse = {
  url: string;
  /** Stops Pulse as a host reboot would, and starts it on the same data. */
  restart: () => void;
  close: () => void;
};

export async function startPulse(): Promise<DisposablePulse> {
  const container = await createContainer("/app", "pulse", "/data", [
    // No release checks against the real GitHub.
    "PULSE_UPDATE_SERVER=http://127.0.0.1:9",
  ]);
  const files = temporaryDirectory();
  try {
    writeFile(
      path.join(files, "data/.bootstrap_token"),
      `${E2E_CREDENTIALS.bootstrapToken}\n`,
      0o600,
    );
    copyInto(container, files);
    run("docker", "start", container.name);
  } catch (error) {
    container.remove();
    throw error;
  } finally {
    fs.rmSync(files, { recursive: true, force: true });
  }
  return {
    url: container.url,
    restart: () => run("docker", "restart", container.name),
    close: container.remove,
  };
}

type SigningKey = { privatePath: string; publicKey: string };

function createKey(directory: string, name: string): SigningKey {
  const privatePath = path.join(directory, name);
  run("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", "pulse-installer", "-f", privatePath);
  return {
    privatePath,
    publicKey: fs.readFileSync(`${privatePath}.pub`, "utf8").trim(),
  };
}

/**
 * Pulse installed the way a Linux host has it, plus a release server offering
 * the next version of the same build. A container install never replaces its
 * own binary, so this one looks like a host: /opt/pulse, the systemd unit Pulse
 * checks for, and Docker's restart policy in place of systemd's.
 *
 * Both versions are the binary of the image under test. Only two constants of
 * equal length are changed in them: the version, and the pinned release key,
 * so that releases can be signed here. Verification itself is untouched.
 */
export type InstalledPulse = {
  url: string;
  version: string;
  releaseVersion: string;
  /** Signs the offered release with the key this Pulse trusts, or another. */
  signRelease: (signer: "trusted" | "untrusted") => void;
  /** What the binary on disk says it is, whatever the running process says. */
  installedVersion: () => string;
  close: () => Promise<void>;
};

export async function installPulseWithUpdate(): Promise<InstalledPulse> {
  const work = temporaryDirectory();
  let container: Container | undefined;
  let server: http.Server | undefined;
  const close = async () => {
    try {
      container?.remove();
    } finally {
      server?.closeAllConnections();
      server?.close();
      fs.rmSync(work, { recursive: true, force: true });
    }
  };

  try {
    const releases = path.join(work, "releases");
    fs.mkdirSync(releases);
    server = http.createServer();
    await new Promise<void>((resolve, reject) => {
      server!.once("error", reject);
      server!.listen(0, "0.0.0.0", resolve);
    });
    const releaseURL = `http://${TEST_HOST}:${(server.address() as AddressInfo).port}`;
    const installed = await createContainer(
      "/opt/pulse",
      "bin/pulse",
      "/etc/pulse",
      ["PULSE_DOCKER=false", `PULSE_UPDATE_SERVER=${releaseURL}`],
      // The marker file is how Pulse recognises a container.
      "rm -f /.dockerenv",
    );
    container = installed;

    const imageBinary = path.join(work, "pulse");
    run("docker", "cp", `${installed.name}:/app/pulse`, imageBinary);
    const built = run(imageBinary, "--version").match(/^Pulse v(\S+)/)?.[1];
    if (!built) throw new Error(`${IMAGE} does not carry a versioned Pulse`);
    const release = nextVersion(built);

    const trusted = createKey(work, "trusted");
    const untrusted = createKey(work, "untrusted");
    const binary = fs.readFileSync(imageBinary);
    const pinned = binary.toString("latin1").match(RELEASE_KEY)?.[0];
    if (!pinned) throw new Error("The server binary has no pinned release key");
    replaceSameLength(binary, pinned, trusted.publicKey);

    const host = path.join(work, "host");
    writeFile(path.join(host, "opt/pulse/bin/pulse"), binary, 0o755);
    writeFile(path.join(host, "opt/pulse/VERSION"), `v${built}\n`);
    writeFile(
      path.join(host, "etc/pulse/.bootstrap_token"),
      `${E2E_CREDENTIALS.bootstrapToken}\n`,
      0o600,
    );
    writeFile(
      path.join(host, "etc/systemd/system/pulse.service"),
      "[Service]\nUser=pulse\nExecStart=/opt/pulse/bin/pulse\nRestart=always\n",
    );

    const payload = path.join(work, "payload");
    replaceSameLength(binary, `v${built}`, `v${release}`);
    writeFile(path.join(payload, "bin/pulse"), binary, 0o755);
    writeFile(path.join(payload, "VERSION"), `v${release}\n`);
    const arch = process.arch === "arm64" ? "arm64" : "amd64";
    const archiveName = `pulse-v${release}-linux-${arch}.tar.gz`;
    const archive = path.join(releases, archiveName);
    execFileSync("tar", ["-C", payload, "-czf", archive, "bin", "VERSION"], {
      env: { ...process.env, GZIP: "-1" },
      stdio: "pipe",
    });
    const checksum = createHash("sha256").update(fs.readFileSync(archive)).digest("hex");
    fs.writeFileSync(path.join(releases, "SHA256SUMS"), `${checksum}  ${archiveName}\n`);

    const signRelease = (signer: "trusted" | "untrusted") => {
      const key = signer === "trusted" ? trusted : untrusted;
      fs.rmSync(`${archive}.sig`, { force: true });
      run("ssh-keygen", "-q", "-Y", "sign", "-n", "pulse-install", "-f", key.privatePath, archive);
      fs.renameSync(`${archive}.sig`, `${archive}.sshsig`);
    };

    const download = `/download/v${release}/`;
    server.on("request", (request: http.IncomingMessage, response: http.ServerResponse) => {
      const { pathname } = new URL(request.url || "/", releaseURL);
      if (pathname === "/repos/rcourtman/Pulse/releases") {
        response.writeHead(200, { "Content-Type": "application/json" }).end(
          JSON.stringify([
            {
              tag_name: `v${release}`,
              name: `Pulse v${release}`,
              body: "Journey release",
              prerelease: release.includes("-"),
              published_at: new Date().toISOString(),
              assets: [archiveName, "SHA256SUMS"].map((name) => ({
                name,
                browser_download_url: `${releaseURL}${download}${name}`,
              })),
            },
          ]),
        );
        return;
      }
      const file = path.join(releases, path.basename(pathname));
      if (!pathname.startsWith(download) || !fs.existsSync(file)) {
        response.writeHead(404).end();
        return;
      }
      response.writeHead(200, { "Content-Length": fs.statSync(file).size });
      fs.createReadStream(file).pipe(response);
    });

    copyInto(installed, host);
    run("docker", "start", installed.name);
    return {
      url: installed.url,
      version: built,
      releaseVersion: release,
      signRelease,
      installedVersion: () =>
        run("docker", "exec", installed.name, "/opt/pulse/bin/pulse", "--version")
          .match(/^Pulse v(\S+)/)?.[1] ?? "",
      close,
    };
  } catch (error) {
    await close();
    throw error;
  }
}
