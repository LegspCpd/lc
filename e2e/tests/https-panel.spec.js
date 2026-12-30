import { test, expect, request as playwrightRequest } from "@playwright/test";
import { spawn } from "node:child_process";
import { existsSync, mkdtempSync, rmSync } from "node:fs";
import { createServer } from "node:net";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";

const password = process.env.E2E_ADMIN_PASSWORD || "E2E-correct-horse-battery-staple-2026";
const expectedVersion = process.env.E2E_EXPECTED_VERSION || "";
const expectedProfile = process.env.E2E_EXPECTED_PROFILE || "root";
if (!["root", "rootless"].includes(expectedProfile)) throw new Error(`Unknown E2E_EXPECTED_PROFILE: ${expectedProfile}`);
const expectedProfileLabel = expectedProfile === "root" ? "Root-assisted" : "Rootless user";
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

test("optional HTTPS dashboard: real Chromium setup over TLS with Secure session and plaintext loopback unchanged", async ({ browser }) => {
  test.setTimeout(90_000);
  const dataDir = mkdtempSync(join(tmpdir(), "lc-e2e-https-"));
  const usedPorts = new Set();
  const relayPort = await freeLoopbackPort(usedPorts);
  const plainPort = await freeLoopbackPort(usedPorts);
  const tlsPort = await freeLoopbackPort(usedPorts);
  const tlsBase = `https://127.0.0.1:${tlsPort}`;
  const plainBase = `http://127.0.0.1:${plainPort}`;
  const env = { ...process.env };
  for (const key of [
    "LC_PROFILE", "LC_DATA_DIR", "LC_HOST", "LC_RELAY_LISTEN", "LC_PANEL_LISTEN",
    "LC_TLS_CERT", "LC_TLS_KEY", "LC_PANEL_TLS_LISTEN", "LC_PANEL_TLS_CERT", "LC_PANEL_TLS_KEY"
  ]) delete env[key];

  let output = "";
  const capture = chunk => {
    output = (output + chunk.toString()).slice(-12_000);
  };
  const child = spawn(lcdBinary, [
    "-profile", expectedProfile,
    "-data-dir", dataDir,
    "-host", "localhost",
    "-relay-listen", `127.0.0.1:${relayPort}`,
    "-panel-listen", `127.0.0.1:${plainPort}`,
    "-panel-tls-listen", `127.0.0.1:${tlsPort}`
  ], { env, stdio: ["ignore", "pipe", "pipe"] });
  child.stdout.on("data", capture);
  child.stderr.on("data", capture);
  const exited = new Promise(resolve => child.once("exit", resolve));
  let tlsApi;
  let plainApi;
  let context;

  try {
    tlsApi = await playwrightRequest.newContext({ baseURL: tlsBase, ignoreHTTPSErrors: true });
    plainApi = await playwrightRequest.newContext({ baseURL: plainBase });
    let health;
    let lastError;
    for (let attempt = 0; attempt < 75; attempt++) {
      if (child.exitCode !== null) throw new Error(`ephemeral lcd exited before HTTPS was ready:\n${output}`);
      try {
        health = await tlsApi.get("/api/health", { timeout: 1000 });
        if (health.status() === 200) break;
      } catch (error) {
        lastError = error;
      }
      await delay(200);
    }
    if (!health || health.status() !== 200) {
      throw new Error(`HTTPS dashboard did not become ready: ${lastError || "no successful response"}\n${output}`);
    }
    expect(health.headers()["strict-transport-security"]).toBe("max-age=31536000");
    const plainHealth = await plainApi.get("/api/health");
    expect(plainHealth.status()).toBe(200);
    expect(plainHealth.headers()["strict-transport-security"]).toBeUndefined();

    context = await browser.newContext({
      ignoreHTTPSErrors: true,
      viewport: { width: 1440, height: 1000 },
      locale: "en-US",
      timezoneId: "UTC"
    });
    const page = await context.newPage();
    const pageErrors = [];
    page.on("pageerror", error => pageErrors.push(String(error)));
    await page.goto(`${tlsBase}/`);
    expect(new URL(page.url()).protocol).toBe("https:");
    await expect(page.getByRole("heading", { name: "Create your control plane." })).toBeVisible();
    await page.locator("#admin-password").fill(password);
    await page.locator("#confirm-password").fill(password);
    await page.getByRole("button", { name: "Initialize dashboard" }).click();
    await expect(page.getByRole("heading", { name: "Your relay, at a glance." })).toBeVisible();
    if (expectedVersion) await expect(page.locator(".runtime-strip")).toContainText(expectedVersion);
    await expect(page.locator(".runtime-strip")).toContainText(expectedProfileLabel);
    expect(pageErrors).toEqual([]);

    const cookies = await context.cookies(tlsBase);
    const session = cookies.find(cookie => cookie.name === "lc_admin_session");
    expect(session).toMatchObject({ secure: true, httpOnly: true, sameSite: "Strict" });
    await page.reload();
    await expect(page.getByRole("heading", { name: "Your relay, at a glance." })).toBeVisible();
    await expect(page.locator(".runtime-strip")).toContainText(expectedProfileLabel);
    expect(pageErrors).toEqual([]);
  } finally {
    if (context) await context.close().catch(() => {});
    if (tlsApi) await tlsApi.dispose().catch(() => {});
    if (plainApi) await plainApi.dispose().catch(() => {});
    if (child.exitCode === null) {
      child.kill("SIGTERM");
      const stopped = await Promise.race([exited.then(() => true), delay(5000).then(() => false)]);
      if (!stopped && child.exitCode === null) {
        child.kill("SIGKILL");
        await Promise.race([exited, delay(2000)]);
      }
    }
    rmSync(dataDir, { recursive: true, force: true });
  }
});
