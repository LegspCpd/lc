import { test, expect } from "@playwright/test";
import { X509Certificate } from "node:crypto";
import { spawn, spawnSync } from "node:child_process";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, renameSync, rmSync, writeFileSync } from "node:fs";
import { createServer } from "node:net";
import { connect as connectTLS } from "node:tls";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";

const expectedProfile = process.env.E2E_EXPECTED_PROFILE || "root";
if (!["root", "rootless"].includes(expectedProfile)) throw new Error(`Unknown E2E_EXPECTED_PROFILE: ${expectedProfile}`);
const lcBinary = process.env.E2E_LC_BINARY || (expectedProfile === "root"
  ? "/usr/local/bin/lc"
  : join(process.env.HOME || "", ".local", "bin", "lc"));
const lcdBinary = process.env.E2E_LCD_BINARY || join(dirname(lcBinary), "lcd");
if (!existsSync(lcdBinary)) throw new Error(`Installed lcd server not found at ${lcdBinary}; set E2E_LCD_BINARY`);

function delay(milliseconds) {
  return new Promise(resolve => setTimeout(resolve, milliseconds));
}

async function freeLoopbackPort(used) {
  for (;;) {
    const port = await new Promise((resolve, reject) => {
      const probe = createServer();
      probe.once("error", reject);
      probe.listen(0, "127.0.0.1", () => {
        const { port } = probe.address();
        probe.close(error => error ? reject(error) : resolve(port));
      });
    });
    if (!used.has(port)) {
      used.add(port);
      return port;
    }
  }
}

function openssl(args, label) {
  const result = spawnSync("openssl", args, { encoding: "utf8" });
  if (result.error) throw new Error(`${label}: unable to launch openssl: ${result.error.message}`);
  if (result.status !== 0) throw new Error(`${label}: openssl exited ${result.status}: ${result.stderr || result.stdout}`);
}

function createServerIdentity(dir, prefix) {
  const certPath = join(dir, `${prefix}.pem`);
  const keyPath = join(dir, `${prefix}.key`);
  openssl([
    "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-sha256", "-days", "2",
    "-keyout", keyPath, "-out", certPath, "-subj", `/CN=${prefix}`,
    "-addext", "basicConstraints=critical,CA:FALSE",
    "-addext", "keyUsage=critical,digitalSignature,keyEncipherment",
    "-addext", "extendedKeyUsage=serverAuth",
    "-addext", "subjectAltName=DNS:localhost,IP:127.0.0.1"
  ], `${prefix} server certificate`);
  return { certPath, keyPath, serial: new X509Certificate(readFileSync(certPath)).serialNumber };
}

function createClientIdentity(dir, prefix) {
  const caCert = join(dir, `${prefix}-ca.pem`);
  const caKey = join(dir, `${prefix}-ca.key`);
  const clientCert = join(dir, `${prefix}-client.pem`);
  const clientKey = join(dir, `${prefix}-client.key`);
  const clientCSR = join(dir, `${prefix}-client.csr`);
  const extensions = join(dir, `${prefix}-client.ext`);
  openssl([
    "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-sha256", "-days", "2",
    "-keyout", caKey, "-out", caCert, "-subj", `/CN=lc-${prefix}-client-ca`,
    "-addext", "basicConstraints=critical,CA:TRUE",
    "-addext", "keyUsage=critical,keyCertSign,cRLSign"
  ], `${prefix} client CA`);
  openssl([
    "req", "-new", "-newkey", "rsa:2048", "-nodes", "-sha256",
    "-keyout", clientKey, "-out", clientCSR, "-subj", `/CN=lc-${prefix}-browser-client`
  ], `${prefix} client certificate request`);
  writeFileSync(extensions, [
    "basicConstraints=critical,CA:FALSE",
    "keyUsage=critical,digitalSignature",
    "extendedKeyUsage=clientAuth",
    `subjectAltName=DNS:lc-${prefix}-browser-client`,
    ""
  ].join("\n"));
  openssl([
    "x509", "-req", "-in", clientCSR, "-CA", caCert, "-CAkey", caKey, "-CAcreateserial",
    "-out", clientCert, "-days", "2", "-sha256", "-extfile", extensions
  ], `${prefix} client certificate signing`);
  return { caCert, clientCert, clientKey };
}

function replaceAtomically(source, destination) {
  const staging = `${destination}.next`;
  writeFileSync(staging, readFileSync(source), { mode: 0o600 });
  renameSync(staging, destination);
}

function copyAtomically(source, destination) {
  const staging = `${destination}.next`;
  writeFileSync(staging, readFileSync(source), { mode: 0o600 });
  renameSync(staging, destination);
}

// A fresh socket is intentional: Node does not reuse a TLS session here, so a
// successful request really presents the supplied client certificate and the
// returned serial is from a newly negotiated server handshake.
function mtlsHealth(port, client, timeout = 3000) {
  return new Promise((resolve, reject) => {
    let settled = false;
    let received = "";
    const finish = (error, value) => {
      if (settled) return;
      settled = true;
      if (error) reject(error);
      else resolve(value);
    };
    const socket = connectTLS({
      host: "127.0.0.1", port, servername: "localhost", minVersion: "TLSv1.3",
      rejectUnauthorized: false,
      cert: readFileSync(client.clientCert), key: readFileSync(client.clientKey)
    });
    socket.setTimeout(timeout, () => socket.destroy(new Error("mTLS dashboard health timed out")));
    socket.once("secureConnect", () => {
      const peer = socket.getPeerCertificate(true);
      if (!peer || !peer.raw) {
        socket.destroy(new Error("dashboard sent no peer certificate"));
        return;
      }
      try {
        socket.dashboardSerial = new X509Certificate(peer.raw).serialNumber;
      } catch (error) {
        socket.destroy(error);
        return;
      }
      socket.write("GET /api/health HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n\r\n");
    });
    socket.on("data", chunk => {
      received = (received + chunk.toString("utf8")).slice(0, 16_384);
      // Resolve on complete response headers instead of waiting for a FIN.
      // The dashboard may keep the HTTP/1.1 connection alive even after a
      // health response; the handshake and status are the evidence needed.
      const headerEnd = received.indexOf("\r\n\r\n");
      if (headerEnd === -1) return;
      const statusLine = /^HTTP\/1\.1 (\d{3})\b/.exec(received);
      if (!statusLine) {
        finish(new Error(`unexpected dashboard response: ${JSON.stringify(received.slice(0, 120))}`));
        socket.destroy();
        return;
      }
      if (Number(statusLine[1]) !== 200) {
        finish(new Error(`dashboard returned HTTP ${statusLine[1]}`));
        socket.destroy();
        return;
      }
      const serial = socket.dashboardSerial;
      socket.end();
      finish(null, { serial, response: received });
    });
    socket.on("error", error => finish(error));
    socket.on("end", () => {
      if (!socket.dashboardSerial) {
        finish(new Error("TLS closed before the server certificate was observed"));
        return;
      }
      const status = /^HTTP\/1\.1 (\d{3})\b/.exec(received);
      if (!status) {
        finish(new Error(`unexpected dashboard response: ${JSON.stringify(received.slice(0, 120))}`));
        return;
      }
      if (Number(status[1]) !== 200) {
        finish(new Error(`dashboard returned HTTP ${status[1]}`));
        return;
      }
      finish(null, { serial: socket.dashboardSerial, response: received });
    });
  });
}

async function waitForHealth(port, client, serverSerial) {
  const deadline = Date.now() + 20_000;
  let lastError;
  for (;;) {
    try {
      const health = await mtlsHealth(port, client);
      if (health.serial === serverSerial) return health;
      lastError = new Error(`served serial ${health.serial}, waiting for ${serverSerial}`);
    } catch (error) {
      lastError = error;
    }
    if (Date.now() > deadline) throw lastError || new Error("dashboard health deadline exceeded");
    await delay(200);
  }
}

test("opt-in TLS hot reload rotates both dedicated dashboard cert and mTLS CA without restarting lcd", async ({ browser }) => {
  test.setTimeout(120_000);
  const dataDir = mkdtempSync(join(tmpdir(), "lc-e2e-reload-data-"));
  const pkiDir = mkdtempSync(join(tmpdir(), "lc-e2e-reload-pki-"));
  const usedPorts = new Set();
  const relayPort = await freeLoopbackPort(usedPorts);
  const plainPort = await freeLoopbackPort(usedPorts);
  const tlsPort = await freeLoopbackPort(usedPorts);
  const tlsBase = `https://127.0.0.1:${tlsPort}`;
  const plainBase = `http://127.0.0.1:${plainPort}`;
  const liveCert = join(pkiDir, "dashboard-live.pem");
  const liveKey = join(pkiDir, "dashboard-live-key.pem");
  const liveCA = join(pkiDir, "client-trust-live.pem");
  const env = { ...process.env };
  for (const key of [
    "LC_PROFILE", "LC_DATA_DIR", "LC_HOST", "LC_RELAY_LISTEN", "LC_PANEL_LISTEN",
    "LC_TLS_CERT", "LC_TLS_KEY", "LC_PANEL_TLS_LISTEN", "LC_PANEL_TLS_CERT", "LC_PANEL_TLS_KEY",
    "LC_PANEL_TLS_CLIENT_CA", "LC_PANEL_TLS_RELOAD_SECONDS"
  ]) delete env[key];

  let output = "";
  let child;
  let initialContext;
  let reloadedContext;
  const capture = chunk => {
    output = (output + chunk.toString()).slice(-16_000);
  };
  try {
    const firstServer = createServerIdentity(pkiDir, "dashboard-one");
    const secondServer = createServerIdentity(pkiDir, "dashboard-two");
    expect(firstServer.serial).not.toBe(secondServer.serial);
    const firstClient = createClientIdentity(pkiDir, "first");
    const secondClient = createClientIdentity(pkiDir, "second");
    copyAtomically(firstServer.certPath, liveCert);
    copyAtomically(firstServer.keyPath, liveKey);
    copyAtomically(firstClient.caCert, liveCA);

    child = spawn(lcdBinary, [
      "-profile", expectedProfile,
      "-data-dir", dataDir,
      "-host", "localhost",
      "-relay-listen", `127.0.0.1:${relayPort}`,
      "-panel-listen", `127.0.0.1:${plainPort}`,
      "-panel-tls-listen", `127.0.0.1:${tlsPort}`,
      "-panel-tls-cert", liveCert,
      "-panel-tls-key", liveKey,
      "-panel-tls-client-ca", liveCA,
      "-panel-tls-reload-seconds", "1"
    ], { env, stdio: ["ignore", "pipe", "pipe"] });
    child.stdout.on("data", capture);
    child.stderr.on("data", capture);
    const exited = new Promise(resolve => child.once("exit", resolve));
    const assertRunning = () => {
      if (child.exitCode !== null) throw new Error(`ephemeral lcd exited during TLS rotation:\n${output}`);
    };

    try {
      const initialHealth = await waitForHealth(tlsPort, firstClient, firstServer.serial);
      expect(initialHealth.response).toContain("Strict-Transport-Security: max-age=31536000");
      expect((await fetch(`${plainBase}/api/health`)).status).toBe(200);

      initialContext = await browser.newContext({
        ignoreHTTPSErrors: true,
        clientCertificates: [{ origin: tlsBase, certPath: firstClient.clientCert, keyPath: firstClient.clientKey }],
        viewport: { width: 1440, height: 1000 }, locale: "en-US", timezoneId: "UTC"
      });
      const initialPage = await initialContext.newPage();
      await initialPage.goto(`${tlsBase}/`);
      await expect(initialPage.getByRole("heading", { name: "Create your control plane." })).toBeVisible();
      await initialContext.close();
      initialContext = undefined;
      assertRunning();

      // No restart or signal is sent. On separate atomic renames, the server
      // pair and trust bundle move to a completely new PKI generation.
      replaceAtomically(secondServer.certPath, liveCert);
      replaceAtomically(secondServer.keyPath, liveKey);
      replaceAtomically(secondClient.caCert, liveCA);

      const reloadedHealth = await waitForHealth(tlsPort, secondClient, secondServer.serial);
      expect(reloadedHealth.response).toContain("Strict-Transport-Security: max-age=31536000");
      assertRunning();
      let oldClientRejected = false;
      try {
        await mtlsHealth(tlsPort, firstClient);
      } catch {
        oldClientRejected = true;
      }
      expect(oldClientRejected, "removed first-generation client CA was still accepted").toBe(true);

      // A new real Chromium context negotiates the rotated server certificate
      // and client identity and reaches the actual dashboard shell.
      reloadedContext = await browser.newContext({
        ignoreHTTPSErrors: true,
        clientCertificates: [{ origin: tlsBase, certPath: secondClient.clientCert, keyPath: secondClient.clientKey }],
        viewport: { width: 1440, height: 1000 }, locale: "en-US", timezoneId: "UTC"
      });
      const page = await reloadedContext.newPage();
      const pageErrors = [];
      page.on("pageerror", error => pageErrors.push(String(error)));
      await page.goto(`${tlsBase}/`);
      await expect(page.getByRole("heading", { name: "Create your control plane." })).toBeVisible();
      expect(new URL(page.url()).protocol).toBe("https:");
      expect(pageErrors).toEqual([]);
      const plain = await fetch(`${plainBase}/api/health`);
      expect(plain.status).toBe(200);
      expect(plain.headers.get("strict-transport-security")).toBeNull();
    } finally {
      if (child && child.exitCode === null) {
        child.kill("SIGTERM");
        const stopped = await Promise.race([exited.then(() => true), delay(5000).then(() => false)]);
        if (!stopped && child.exitCode === null) {
          child.kill("SIGKILL");
          await Promise.race([exited, delay(2000)]);
        }
      }
    }
  } finally {
    if (initialContext) await initialContext.close().catch(() => {});
    if (reloadedContext) await reloadedContext.close().catch(() => {});
    rmSync(dataDir, { recursive: true, force: true });
    rmSync(pkiDir, { recursive: true, force: true });
  }
});
