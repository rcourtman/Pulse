/**
 * Local stand-ins for the systems Pulse talks to outside itself: a Proxmox VE
 * host, a webhook receiver and a mail server. They run inside the test process,
 * so a journey can drive the real UI and the real backend and then check what
 * actually arrived. Nothing here answers for Pulse.
 */
import { execFileSync } from "node:child_process";
import { X509Certificate } from "node:crypto";
import fs from "node:fs";
import http from "node:http";
import https from "node:https";
import net from "node:net";
import os from "node:os";
import path from "node:path";

const truthy = (value: string | undefined): boolean =>
  ["1", "true", "yes", "on"].includes(String(value || "").trim().toLowerCase());

/**
 * The name Pulse must use to reach this process. The compose stack maps
 * host.docker.internal to the test host, and a managed local backend shares
 * loopback with it.
 */
export const outsideHost = (): string =>
  process.env.PULSE_E2E_OUTSIDE_HOST?.trim() ||
  (truthy(process.env.PULSE_E2E_USE_LOCAL_BACKEND)
    ? "127.0.0.1"
    : "host.docker.internal");

/** Loopback, plus the range Docker allocates its bridge gateways from. */
export const OUTSIDE_HOST_CIDRS = "127.0.0.1/32,172.16.0.0/12";

const listen = async (server: net.Server): Promise<number> => {
  await new Promise<void>((resolve, reject) => {
    server.once("error", reject);
    server.listen(0, "0.0.0.0", () => {
      server.off("error", reject);
      resolve();
    });
  });
  return (server.address() as net.AddressInfo).port;
};

const closeServer = (server: http.Server | https.Server): Promise<void> =>
  new Promise((resolve) => {
    server.close(() => resolve());
    server.closeAllConnections();
  });

export type WebhookDelivery = {
  path: string;
  body: Record<string, any>;
};

export type WebhookReceiver = {
  url: string;
  deliveries: WebhookDelivery[];
  close: () => Promise<void>;
};

export async function startWebhookReceiver(): Promise<WebhookReceiver> {
  const deliveries: WebhookDelivery[] = [];
  const server = http.createServer((request, response) => {
    const chunks: Buffer[] = [];
    request.on("data", (chunk) => chunks.push(chunk));
    request.on("end", () => {
      const raw = Buffer.concat(chunks).toString("utf8");
      try {
        deliveries.push({ path: request.url || "", body: JSON.parse(raw) });
        response.writeHead(200).end("ok");
      } catch {
        // Keep what arrived, so a malformed payload is a visible failure.
        deliveries.push({ path: request.url || "", body: { malformed: raw } });
        response.writeHead(400).end();
      }
    });
  });
  const port = await listen(server);
  return {
    url: `http://${outsideHost()}:${port}/pulse-alerts`,
    deliveries,
    close: () => closeServer(server),
  };
}

export type ReceivedMail = {
  from: string;
  to: string[];
  subject: string;
  raw: string;
};

export type MailServer = {
  host: string;
  port: number;
  messages: ReceivedMail[];
  close: () => Promise<void>;
};

const decodeHeader = (value: string): string =>
  value
    .replace(/\?=\s+=\?/g, "?==?")
    .replace(/=\?utf-8\?([bq])\?([^?]*)\?=/gi, (_, encoding, text) =>
      String(encoding).toLowerCase() === "b"
        ? Buffer.from(text, "base64").toString("utf8")
        : Buffer.from(
            text
              .replace(/_/g, " ")
              .replace(/=([0-9A-F]{2})/gi, (_m: string, hex: string) =>
                String.fromCharCode(parseInt(hex, 16)),
              ),
            "latin1",
          ).toString("utf8"),
    );

/** A mail server that accepts every message, without TLS or a login. */
export async function startMailServer(): Promise<MailServer> {
  const messages: ReceivedMail[] = [];
  const sockets = new Set<net.Socket>();
  const server = net.createServer((socket) => {
    sockets.add(socket);
    socket.on("close", () => sockets.delete(socket));
    socket.on("error", () => socket.destroy());
    socket.setEncoding("utf8");
    let pending = "";
    let from = "";
    let to: string[] = [];
    let data: string[] | null = null;
    const reply = (line: string) => socket.write(`${line}\r\n`);
    const address = (line: string) => line.match(/<([^>]*)>/)?.[1] ?? "";
    reply("220 mail.journey.test ESMTP");
    socket.on("data", (chunk) => {
      pending += chunk;
      for (;;) {
        const end = pending.indexOf("\r\n");
        if (end < 0) return;
        const line = pending.slice(0, end);
        pending = pending.slice(end + 2);
        if (data) {
          if (line !== ".") {
            data.push(line.startsWith("..") ? line.slice(1) : line);
            continue;
          }
          const raw = data.join("\r\n");
          const headers = raw
            .split("\r\n\r\n", 1)[0]
            .replace(/\r\n[ \t]+/g, " ");
          const subject = headers.match(/^Subject: (.*)$/im)?.[1] ?? "";
          messages.push({ from, to, subject: decodeHeader(subject), raw });
          data = null;
          reply("250 accepted");
          continue;
        }
        const verb = line.split(/[ :]/, 1)[0].toUpperCase();
        if (verb === "EHLO" || verb === "HELO") {
          reply("250 mail.journey.test");
        } else if (verb === "MAIL") {
          from = address(line);
          to = [];
          reply("250 ok");
        } else if (verb === "RCPT") {
          to.push(address(line));
          reply("250 ok");
        } else if (verb === "DATA") {
          data = [];
          reply("354 go ahead");
        } else if (verb === "RSET" || verb === "NOOP") {
          reply("250 ok");
        } else if (verb === "QUIT") {
          reply("221 bye");
          socket.end();
        } else {
          reply("502 not implemented");
        }
      }
    });
  });
  const port = await listen(server);
  return {
    host: outsideHost(),
    port,
    messages,
    close: () =>
      new Promise((resolve) => {
        server.close(() => resolve());
        for (const socket of sockets) socket.destroy();
      }),
  };
}

export type ProxmoxHost = {
  url: string;
  /** SHA-256 fingerprint of its certificate, as Proxmox shows it. */
  fingerprint: string;
  tokenId: string;
  tokenSecret: string;
  node: string;
  vm: { vmid: number; name: string };
  container: { vmid: number; name: string };
  /** What the node reports from now on. Pulse sees it on its next poll. */
  report: { nodeCpu: number };
  /** Requests that arrived without the token this host issued. */
  refused: string[];
  close: () => Promise<void>;
};

const GiB = 1024 ** 3;

/**
 * A single Proxmox VE host with one VM and one container, served over HTTPS
 * with a self-signed certificate as a fresh Proxmox install does. It answers
 * the reads a standalone node needs and 404s the rest.
 */
export async function startProxmoxHost(
  name: string,
  address = outsideHost(),
): Promise<ProxmoxHost> {
  const certificateDir = fs.mkdtempSync(
    path.join(os.tmpdir(), "pulse-journey-pve-"),
  );
  let tls: { key: Buffer; cert: Buffer };
  try {
    const key = path.join(certificateDir, "key.pem");
    const cert = path.join(certificateDir, "cert.pem");
    execFileSync(
      "openssl",
      [
        ..."req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1".split(" "),
        ...["-nodes", "-days", "2", "-subj", `/CN=${name}`],
        ...["-keyout", key, "-out", cert],
      ],
      { stdio: "pipe" },
    );
    tls = { key: fs.readFileSync(key), cert: fs.readFileSync(cert) };
  } finally {
    fs.rmSync(certificateDir, { recursive: true, force: true });
  }

  const host: Omit<ProxmoxHost, "url" | "close"> = {
    fingerprint: new X509Certificate(tls.cert).fingerprint256,
    tokenId: "pulse@pam!journey",
    tokenSecret: "11111111-2222-3333-4444-555555555555",
    node: name,
    vm: { vmid: 101, name: `${name}-vm` },
    container: { vmid: 102, name: `${name}-ct` },
    report: { nodeCpu: 0.21 },
    refused: [],
  };
  const guest = { status: "running", cpu: 0.12, cpus: 2, uptime: 5000 };
  const guestUsage = {
    mem: 1 * GiB,
    maxmem: 4 * GiB,
    disk: 5 * GiB,
    maxdisk: 32 * GiB,
    netin: 1000,
    netout: 1000,
    diskread: 0,
    diskwrite: 0,
  };
  const nodeUsage = () => ({
    cpu: host.report.nodeCpu,
    maxcpu: 8,
    mem: 8 * GiB,
    maxmem: 32 * GiB,
    disk: 20 * GiB,
    maxdisk: 100 * GiB,
    uptime: 86_400,
  });
  const nodePath = `/nodes/${name}`;
  const read = (pathname: string): unknown => {
    switch (pathname) {
      case "/version":
        return { version: "8.4.1", release: "8.4", repoid: "journey" };
      case "/nodes":
        return [
          {
            node: name,
            id: `node/${name}`,
            type: "node",
            status: "online",
            ...nodeUsage(),
          },
        ];
      case "/cluster/status":
        return [
          {
            type: "node",
            id: `node/${name}`,
            name,
            nodeid: 0,
            online: 1,
            local: 1,
            ip: "192.0.2.10",
          },
        ];
      case "/cluster/resources":
        return [
          { ...guest, ...guestUsage, ...host.vm, type: "qemu" },
          { ...guest, ...guestUsage, ...host.container, type: "lxc" },
        ].map((resource) => ({
          ...resource,
          id: `${resource.type}/${resource.vmid}`,
          node: name,
          maxcpu: resource.cpus,
          template: 0,
        }));
      case `${nodePath}/status`:
        return {
          cpu: host.report.nodeCpu,
          uptime: 86_400,
          loadavg: ["0.50", "0.40", "0.30"],
          kversion: "Linux 6.8.12-journey",
          pveversion: "pve-manager/8.4.1/journey",
          cpuinfo: { model: "Journey CPU", cores: 8, sockets: 1, cpus: 8 },
          memory: {
            total: 32 * GiB,
            used: 8 * GiB,
            free: 24 * GiB,
            available: 24 * GiB,
          },
          rootfs: {
            total: 100 * GiB,
            used: 20 * GiB,
            free: 80 * GiB,
            avail: 80 * GiB,
          },
          swap: { total: 0, used: 0, free: 0 },
        };
      case `${nodePath}/qemu`:
        return [{ ...guest, ...guestUsage, ...host.vm }];
      case `${nodePath}/lxc`:
        return [{ ...guest, ...guestUsage, ...host.container, type: "lxc" }];
      case `${nodePath}/qemu/${host.vm.vmid}/status/current`:
        return { ...guest, ...guestUsage, ...host.vm };
      case `${nodePath}/lxc/${host.container.vmid}/status/current`:
        return { ...guest, ...guestUsage, ...host.container, type: "lxc" };
      case `${nodePath}/qemu/${host.vm.vmid}/config`:
        return { name: host.vm.name, ostype: "l26", cores: 2, memory: "4096" };
      case `${nodePath}/lxc/${host.container.vmid}/config`:
        return { hostname: host.container.name, ostype: "debian", cores: 2 };
      case "/storage":
        return [{ storage: "local", type: "dir", content: "images,rootdir" }];
      case `${nodePath}/storage`:
        return [
          {
            storage: "local",
            type: "dir",
            content: "images,rootdir",
            active: 1,
            enabled: 1,
            shared: 0,
            total: 100 * GiB,
            used: 20 * GiB,
            avail: 80 * GiB,
          },
        ];
      case "/cluster/replication":
      case `${nodePath}/tasks`:
      case `${nodePath}/disks/list`:
      case `${nodePath}/disks/zfs`:
      case `${nodePath}/apt/update`:
      case `${nodePath}/network`:
      case `${nodePath}/rrddata`:
      case `${nodePath}/storage/local/content`:
      case `${nodePath}/qemu/${host.vm.vmid}/snapshot`:
      case `${nodePath}/lxc/${host.container.vmid}/snapshot`:
      case `${nodePath}/lxc/${host.container.vmid}/interfaces`:
        return [];
      default:
        return undefined;
    }
  };

  const server = https.createServer(tls, (request, response) => {
    const { pathname } = new URL(request.url || "/", "https://proxmox.invalid");
    const answer = (status: number, body: unknown) =>
      response
        .writeHead(status, { "Content-Type": "application/json" })
        .end(JSON.stringify(body));
    const expected = `PVEAPIToken=${host.tokenId}=${host.tokenSecret}`;
    if (request.headers.authorization !== expected) {
      host.refused.push(pathname);
      answer(401, { data: null });
      return;
    }
    const data =
      request.method === "GET"
        ? read(pathname.replace(/^\/api2\/json/, ""))
        : undefined;
    if (data === undefined) answer(404, { data: null });
    else answer(200, { data });
  });
  const port = await listen(server);
  return Object.assign(host, {
    url: `https://${address}:${port}`,
    close: () => closeServer(server),
  });
}
