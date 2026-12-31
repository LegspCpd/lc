import { test, expect, request as playwrightRequest } from "@playwright/test";
import { spawn } from "node:child_process";
import { existsSync, mkdtempSync, rmSync } from "node:fs";
import { createServer } from "node:net";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";

const password = process.env.E2E_ADMIN_PASSWORD || "E2E-correct-horse-battery-staple-2026";
const expectedProfile = process.env.E2E_EXPECTED_PROFILE || "root";
if (!["root", "rootless"].includes(expectedProfile)) {
  throw new Error(`Unknown E2E_EXPECTED_PROFILE: ${expectedProfile}`);
}
const lcBinary = process.env.E2E_LC_BINARY || (expectedProfile === "root"
  ? "/usr/local/bin/lc"
  : join(process.env.HOME || "", ".local", "bin", "lc"));
const lcdBinary = process.env.E2E_LCD_BINARY || join(dirname(lcBinary), "lcd");
if (!existsSync(lcdBinary)) {
  throw new Error(`Installed lcd server not found at ${lcdBinary}; set E2E_LCD_BINARY`);
}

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

test("opt-in per-account login failure throttle: real Chromium 429 feedback and recovery", async ({ browser }) => {
  test.setTimeout(90_000);
  const dataDir = mkdtempSync(join(tmpdir(), "lc-e2e-throttle-"));
  const usedPorts = new Set();
  const relayPort = await freeLoopbackPort(usedPorts);
  const panelPort = await freeLoopbackPort(usedPorts);
  const base = `http://127.0.0.1:${panelPort}`;
  const env = { ...process.env };
  for (const key of [
    "LC_PROFILE", "LC_DATA_DIR", "LC_HOST", "LC_RELAY_LISTEN", "LC_PANEL_LISTEN",
    "LC_TLS_CERT", "LC_TLS_KEY", "LC_PANEL_TLS_LISTEN", "LC_PANEL_TLS_CERT", "LC_PANEL_TLS_KEY",
    "LC_LOGIN_THROTTLE_FAILURES", "LC_LOGIN_THROTTLE_SECONDS"
  ]) {
    delete env[key];
  }

  let output = "";
  const capture = chunk => {
    output = (output + chunk.toString()).slice(-12_000);
  };
  const child = spawn(lcdBinary, [
    "-profile", expectedProfile,
    "-data-dir", dataDir,
    "-host", "localhost",
    "-relay-listen", `127.0.0.1:${relayPort}`,
    "-panel-listen", `127.0.0.1:${panelPort}`,
    "-login-throttle-failures", "3",
    "-login-throttle-seconds", "3"
  ], { env, stdio: ["ignore", "pipe", "pipe"] });
  child.stdout.on("data", capture);
  child.stderr.on("data", capture);
  const exited = new Promise(resolve => child.once("exit", resolve));
  let api;
  let context;

  try {
    api = await playwrightRequest.newContext({ baseURL: base });
    let health;
    let lastError;
    for (let attempt = 0; attempt < 75; attempt++) {
      if (child.exitCode !== null) {
        throw new Error(`ephemeral lcd exited before the throttle panel was ready:\n${output}`);
      }
      try {
        health = await api.get("/api/health", { timeout: 1000 });
        if (health.status() === 200) break;
      } catch (error) {
        lastError = error;
      }
      await delay(200);
    }
    if (!health || health.status() !== 200) {
      throw new Error(`throttle dashboard did not become ready: ${lastError || "no successful response"}\n${output}`);
    }

    context = await browser.newContext({ viewport: { width: 1440, height: 1000 }, locale: "en-US", timezoneId: "UTC" });
    const page = await context.newPage();
    const pageErrors = [];
    page.on("pageerror", error => pageErrors.push(String(error)));
    await page.goto(`${base}/`);
    await expect(page.getByRole("heading", { name: "Create your control plane." })).toBeVisible();
    await page.locator("#admin-password").fill(password);
    await page.locator("#confirm-password").fill(password);
    await page.getByRole("button", { name: "Initialize dashboard" }).click();
    await expect(page.getByRole("heading", { name: "Your relay, at a glance." })).toBeVisible();
    await page.getByRole("button", { name: "Sign out" }).click();
    await expect(page.getByRole("heading", { name: "Welcome back." })).toBeVisible();

    const wrongPassword = "Wrong throttle acceptance password! 2027";
    const attempt = async value => {
      await page.locator("#admin-password").fill(value);
      await page.getByRole("button", { name: "Unlock dashboard" }).click();
    };
    await attempt(wrongPassword);
    await expect(page.getByRole("alert")).toHaveText("Unable to sign in right now.");
    await attempt(wrongPassword);
    await expect(page.getByRole("alert")).toHaveText("Unable to sign in right now.");
    await attempt(wrongPassword);
    await expect(page.getByRole("alert")).toHaveText("Too many failed attempts. Try again shortly.");

    // While the account key is locked, even the correct password is refused:
    // the browser shows the dedicated throttle message and receives no session.
    await attempt(password);
    await expect(page.getByRole("alert")).toHaveText("Too many failed attempts. Try again shortly.");
    await expect(page.getByRole("heading", { name: "Welcome back." })).toBeVisible();
    expect((await context.cookies(base)).some(cookie => cookie.name === "lc_admin_session")).toBe(false);

    const limited = await page.evaluate(async candidate => {
      const response = await fetch("/api/auth/login", {
        method: "POST",
        credentials: "same-origin",
        cache: "no-store",
        headers: { "X-LC-Request": "dashboard", "Content-Type": "application/json" },
        body: JSON.stringify({ password: candidate })
      });
      return {
        status: response.status,
        retryAfter: response.headers.get("Retry-After"),
        setCookie: response.headers.get("Set-Cookie"),
        body: await response.text()
      };
    }, password);
    expect(limited.status).toBe(429);
    expect(limited.setCookie).toBeNull();
    expect(limited.body).toContain("too many failed sign-in attempts; try again later");
    expect(limited.retryAfter).toMatch(/^[1-3]$/);

    // The lockout is a fixed window that is not extended by blocked attempts.
    await delay(3400);
    await attempt(password);
    await expect(page.getByRole("heading", { name: "Your relay, at a glance." })).toBeVisible();

    const trail = await page.evaluate(async () => {
      const response = await fetch("/api/auth-audit", {
        credentials: "same-origin",
        cache: "no-store",
        headers: { "X-LC-Request": "dashboard" }
      });
      return { status: response.status, data: await response.json() };
    });
    expect(trail.status).toBe(200);
    expect(trail.data.events[0]).toMatchObject({
      outcome: "success", name: "Primary administrator", role: "admin", status: 200, method: "POST", path: "/api/auth/login"
    });
    const failures = trail.data.events.filter(event => event.outcome === "failure");
    expect(failures.filter(event => event.status === 401)).toHaveLength(2);
    expect(failures.filter(event => event.status === 429)).toHaveLength(3);
    for (const event of failures) {
      expect(event.name).toBe("Primary administrator");
      expect(event.role).toBeUndefined();
      expect(event.operator).toBeUndefined();
    }
    expect(JSON.stringify(trail.data)).not.toContain(password);
    expect(JSON.stringify(trail.data)).not.toContain(wrongPassword);
    expect(pageErrors).toEqual([]);
  } finally {
    if (context) await context.close().catch(() => {});
    if (api) await api.dispose().catch(() => {});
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
