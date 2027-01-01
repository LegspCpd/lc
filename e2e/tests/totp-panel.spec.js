import { test, expect, request as playwrightRequest } from "@playwright/test";
import { spawn } from "node:child_process";
import { createHmac } from "node:crypto";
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

function decodeBase32(secret) {
  const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567";
  const clean = secret.toUpperCase().replace(/\s+/g, "").replace(/=+$/, "");
  let bits = 0;
  let value = 0;
  const out = [];
  for (const char of clean) {
    const index = alphabet.indexOf(char);
    if (index < 0) throw new Error(`Invalid base32 character in TOTP secret: ${char}`);
    value = (value << 5) | index;
    bits += 5;
    if (bits >= 8) {
      out.push((value >>> (bits - 8)) & 0xff);
      bits -= 8;
      value &= (1 << bits) - 1;
    }
  }
  return Buffer.from(out);
}

function totpAtStep(secret, step) {
  const message = Buffer.alloc(8);
  message.writeUInt32BE(Math.floor(step / 0x100000000), 0);
  message.writeUInt32BE(step >>> 0, 4);
  const digest = createHmac("sha1", decodeBase32(secret)).update(message).digest();
  const offset = digest[digest.length - 1] & 0x0f;
  const binary = ((digest[offset] & 0x7f) << 24) |
    (digest[offset + 1] << 16) | (digest[offset + 2] << 8) | digest[offset + 3];
  return String(binary % 1000000).padStart(6, "0");
}

function currentStep(now = Date.now()) {
  return Math.floor(now / 30000);
}

function currentTotp(secret, now = Date.now()) {
  return totpAtStep(secret, currentStep(now));
}

function wrongTotp(secret, now = Date.now()) {
  const step = currentStep(now);
  const accepted = new Set([step - 1, step, step + 1].map(candidate => totpAtStep(secret, candidate)));
  for (let i = 0; i < 1000000; i++) {
    const code = String(i).padStart(6, "0");
    if (!accepted.has(code)) return code;
  }
  throw new Error("Could not derive a rejected TOTP code");
}

async function freshTotp(secret, previous) {
  for (let attempt = 0; attempt < 160; attempt++) {
    const code = currentTotp(secret);
    if (code !== previous) return code;
    await delay(250);
  }
  throw new Error("Timed out waiting for a fresh TOTP window");
}

test("optional TOTP for named operators: real Chromium enrolment, challenge, replay and disable", async ({ browser }) => {
  test.setTimeout(120_000);
  const dataDir = mkdtempSync(join(tmpdir(), "lc-e2e-totp-"));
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
    "-panel-listen", `127.0.0.1:${panelPort}`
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
        throw new Error(`ephemeral lcd exited before the TOTP panel was ready:\n${output}`);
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
      throw new Error(`TOTP dashboard did not become ready: ${lastError || "no successful response"}\n${output}`);
    }

    context = await browser.newContext({ viewport: { width: 1440, height: 1000 }, locale: "en-US", timezoneId: "UTC" });
    const page = await context.newPage();
    const pageErrors = [];
    page.on("pageerror", error => pageErrors.push(String(error)));
    const primaryNav = page.getByRole("navigation", { name: "Primary" });
    const sessionCookiePresent = async () => (await context.cookies(base)).some(cookie => cookie.name === "lc_admin_session");

    await page.goto(`${base}/`);
    await expect(page.getByRole("heading", { name: "Create your control plane." })).toBeVisible();
    await page.locator("#admin-password").fill(password);
    await page.locator("#confirm-password").fill(password);
    await page.getByRole("button", { name: "Initialize dashboard" }).click();
    await expect(page.getByRole("heading", { name: "Your relay, at a glance." })).toBeVisible();

    const viewerName = "TOTP Viewer";
    const viewerPassword = "Viewer TOTP Acceptance! 2026";
    await primaryNav.getByRole("button", { name: "Operators", exact: true }).click();
    await expect(page.getByRole("heading", { name: "Operators", exact: true })).toBeVisible();
    await page.getByRole("button", { name: "New operator", exact: true }).click();
    let dialog = page.getByRole("dialog");
    await expect(dialog.getByRole("heading", { name: "Create an operator" })).toBeVisible();
    await dialog.locator("#operator-name").fill(viewerName);
    await dialog.locator("#operator-password").fill(viewerPassword);
    await dialog.locator("#operator-confirm").fill(viewerPassword);
    await dialog.getByRole("button", { name: "Create operator", exact: true }).click();
    await expect(dialog).toHaveCount(0);
    const viewerRow = page.getByRole("row", { name: /TOTP Viewer/ });
    await expect(viewerRow).toBeVisible();
    await expect(viewerRow.locator(".totp-badge")).toHaveCount(0);
    const operatorId = await page.evaluate(async name => {
      const response = await fetch("/api/operators", {
        credentials: "same-origin", cache: "no-store", headers: { "X-LC-Request": "dashboard" }
      });
      const data = await response.json();
      return data.operators.find(item => item.name === name)?.id || "";
    }, viewerName);
    expect(operatorId).not.toBe("");

    // Enrolment discloses the setup key once; a rejected code keeps it pending.
    await viewerRow.getByRole("button", { name: `Two-factor authentication — ${viewerName}` }).click();
    dialog = page.getByRole("dialog");
    await expect(dialog.getByRole("heading", { name: "Add two-factor authentication" })).toBeVisible();
    await dialog.getByRole("button", { name: "Generate setup key" }).click();
    await expect(dialog.getByRole("heading", { name: "Enter this setup key in your authenticator" })).toBeVisible();
    const secret = (await dialog.locator(".totp-setup-card .secret-field code").nth(0).textContent())?.trim() || "";
    const uri = (await dialog.locator(".totp-setup-card .secret-field code").nth(1).textContent())?.trim() || "";
    expect(secret).toMatch(/^[A-Z2-7]{32}$/);
    expect(uri).toMatch(/^otpauth:\/\/totp\//);
    expect(uri).toContain(`secret=${secret}`);

    await dialog.locator("#operator-totp-code").fill(wrongTotp(secret));
    await dialog.getByRole("button", { name: "Confirm and enable" }).click();
    await expect(dialog.getByRole("alert")).toHaveText("That code was not accepted. Check your authenticator's clock and try again.");
    const confirmCode = await freshTotp(secret, "");
    await dialog.locator("#operator-totp-code").fill(confirmCode);
    await dialog.getByRole("button", { name: "Confirm and enable" }).click();
    // Recovery codes are disclosed exactly once in a locked dialog; the Done
    // button stays disabled until the operator confirms they were saved.
    await expect(dialog.getByRole("heading", { name: "Save your recovery codes" })).toBeVisible();
    await expect(dialog).toContainText("10 one-time codes");
    await expect(dialog).not.toContainText(secret);
    const recoveryCodes = (await dialog.locator(".recovery-grid code").allTextContents()).map(code => code.trim());
    expect(recoveryCodes).toHaveLength(10);
    expect(new Set(recoveryCodes).size).toBe(10);
    for (const code of recoveryCodes) expect(code).toMatch(/^[A-Z0-9]{5}-[A-Z0-9]{5}$/);
    await page.keyboard.press("Escape");
    await expect(dialog.getByRole("heading", { name: "Save your recovery codes" })).toBeVisible();
    const doneButton = dialog.getByRole("button", { name: "Done", exact: true });
    await expect(doneButton).toBeDisabled();
    await dialog.getByRole("checkbox", { name: "I have saved these codes" }).check();
    await expect(doneButton).toBeEnabled();
    await doneButton.click();
    await expect(dialog).toHaveCount(0);
    await expect(viewerRow.locator(".totp-badge")).toHaveText("2FA");

    // The named account now needs the password and a current code. Missing and
    // wrong codes keep the sign-in page and issue no session cookie.
    await page.getByRole("button", { name: "Sign out" }).click();
    await expect(page.getByRole("heading", { name: "Welcome back." })).toBeVisible();
    await page.locator("#operator-username").fill(viewerName);
    await expect(page.locator("#operator-totp")).toBeVisible();
    await page.locator("#admin-password").fill(viewerPassword);
    await page.getByRole("button", { name: "Unlock dashboard" }).click();
    await expect(page.getByRole("alert")).toHaveText("Enter the current verification code for this account.");
    expect(await sessionCookiePresent()).toBe(false);

    const wrongCode = wrongTotp(secret);
    await page.locator("#operator-totp").fill(wrongCode);
    await page.getByRole("button", { name: "Unlock dashboard" }).click();
    await expect(page.getByRole("alert")).toHaveText("That verification code was not accepted.");
    expect(await sessionCookiePresent()).toBe(false);

    const loginCode = await freshTotp(secret, wrongCode);
    await page.locator("#operator-totp").fill(loginCode);
    await page.getByRole("button", { name: "Unlock dashboard" }).click();
    await expect(page.getByRole("heading", { name: "Your relay, at a glance." })).toBeVisible();
    await expect(page.locator(".admin-chip small")).toHaveText(viewerName);

    // Viewer role still cannot manage another account's factor directly.
    const viewerTOTPStatus = await page.evaluate(async id => {
      const response = await fetch(`/api/operators/${encodeURIComponent(id)}/totp`, {
        method: "POST", credentials: "same-origin", cache: "no-store",
        headers: { "X-LC-Request": "dashboard", "Content-Type": "application/json" }, body: "{}"
      });
      return response.status;
    }, operatorId);
    expect(viewerTOTPStatus).toBe(403);

    // Reusing the consumed code is rejected even though the secret is valid.
    await page.getByRole("button", { name: "Sign out" }).click();
    await expect(page.getByRole("heading", { name: "Welcome back." })).toBeVisible();
    await page.locator("#operator-username").fill(viewerName);
    await page.locator("#admin-password").fill(viewerPassword);
    await page.locator("#operator-totp").fill(loginCode);
    await page.getByRole("button", { name: "Unlock dashboard" }).click();
    await expect(page.getByRole("alert")).toHaveText("That verification code was not accepted.");
    expect(await sessionCookiePresent()).toBe(false);

    const nextCode = await freshTotp(secret, loginCode);
    await page.locator("#operator-totp").fill(nextCode);
    await page.getByRole("button", { name: "Unlock dashboard" }).click();
    await expect(page.getByRole("heading", { name: "Your relay, at a glance." })).toBeVisible();
    await expect(page.locator(".admin-chip small")).toHaveText(viewerName);
    await page.getByRole("button", { name: "Sign out" }).click();
    await expect(page.getByRole("heading", { name: "Welcome back." })).toBeVisible();

    // Recovery codes sign the account in once each, accept pasted lowercase
    // codes without the dash, and never create a session when rejected.
    await page.locator("#operator-username").fill(viewerName);
    await page.locator("#admin-password").fill(viewerPassword);
    await expect(page.locator("#operator-totp")).toBeVisible();
    await page.getByRole("button", { name: "Use a recovery code instead" }).click();
    await expect(page.locator("#operator-recovery-code")).toBeVisible();
    await expect(page.locator("#operator-totp")).toHaveCount(0);
    await page.getByRole("button", { name: "Unlock dashboard" }).click();
    await expect(page.getByRole("alert")).toHaveText("Enter an unused recovery code for this account.");
    expect(await sessionCookiePresent()).toBe(false);

    await page.locator("#operator-recovery-code").fill("BAD-CODE");
    await page.getByRole("button", { name: "Unlock dashboard" }).click();
    await expect(page.getByRole("alert")).toHaveText("That recovery code was not accepted or was already used.");
    expect(await sessionCookiePresent()).toBe(false);

    const firstRecovery = recoveryCodes[0];
    await page.locator("#operator-recovery-code").fill(firstRecovery.replace("-", "").toLowerCase());
    await page.getByRole("button", { name: "Unlock dashboard" }).click();
    await expect(page.getByRole("heading", { name: "Your relay, at a glance." })).toBeVisible();
    await expect(page.locator(".admin-chip small")).toHaveText(viewerName);
    await page.getByRole("button", { name: "Sign out" }).click();
    await expect(page.getByRole("heading", { name: "Welcome back." })).toBeVisible();

    // A spent recovery code is rejected on replay, while the next unused code
    // still signs in.
    await page.locator("#operator-username").fill(viewerName);
    await page.locator("#admin-password").fill(viewerPassword);
    await page.getByRole("button", { name: "Use a recovery code instead" }).click();
    await page.locator("#operator-recovery-code").fill(firstRecovery);
    await page.getByRole("button", { name: "Unlock dashboard" }).click();
    await expect(page.getByRole("alert")).toHaveText("That recovery code was not accepted or was already used.");
    expect(await sessionCookiePresent()).toBe(false);
    await page.locator("#operator-recovery-code").fill(recoveryCodes[1]);
    await page.getByRole("button", { name: "Unlock dashboard" }).click();
    await expect(page.getByRole("heading", { name: "Your relay, at a glance." })).toBeVisible();
    await expect(page.locator(".admin-chip small")).toHaveText(viewerName);
    await page.getByRole("button", { name: "Sign out" }).click();
    await expect(page.getByRole("heading", { name: "Welcome back." })).toBeVisible();

    // The primary administrator keeps password-only access and can inspect or
    // turn off the named account's factor.
    await page.locator("#admin-password").fill(password);
    await page.getByRole("button", { name: "Unlock dashboard" }).click();
    await expect(page.getByRole("heading", { name: "Your relay, at a glance." })).toBeVisible();
    await primaryNav.getByRole("button", { name: "Operators", exact: true }).click();
    await expect(page.getByRole("heading", { name: "Operators", exact: true })).toBeVisible();
    await expect(viewerRow.locator(".totp-badge")).toHaveText("2FA");
    await viewerRow.getByRole("button", { name: `Two-factor authentication — ${viewerName}` }).click();
    dialog = page.getByRole("dialog");
    await expect(dialog.getByRole("heading", { name: "Two-factor authentication is on" })).toBeVisible();
    await expect(dialog).not.toContainText(secret);
    await expect(dialog).toContainText("8 unused recovery codes remain");

    // Regenerating replaces every unused code; the fresh set is disclosed once
    // behind the same locked acknowledgement step.
    await dialog.getByRole("button", { name: "Regenerate recovery codes" }).click();
    await expect(dialog.getByRole("heading", { name: "Save your recovery codes" })).toBeVisible();
    const regeneratedCodes = (await dialog.locator(".recovery-grid code").allTextContents()).map(code => code.trim());
    expect(regeneratedCodes).toHaveLength(10);
    expect(new Set(regeneratedCodes).size).toBe(10);
    for (const code of regeneratedCodes) {
      expect(code).toMatch(/^[A-Z0-9]{5}-[A-Z0-9]{5}$/);
      expect(recoveryCodes).not.toContain(code);
    }
    const doneAfterRegenerate = dialog.getByRole("button", { name: "Done", exact: true });
    await expect(doneAfterRegenerate).toBeDisabled();
    await dialog.getByRole("checkbox", { name: "I have saved these codes" }).check();
    await expect(doneAfterRegenerate).toBeEnabled();
    await doneAfterRegenerate.click();
    await expect(dialog).toHaveCount(0);
    await expect(page.getByRole("heading", { name: "Operators", exact: true })).toBeVisible();
    await expect(viewerRow.locator(".totp-badge")).toHaveText("2FA");

    // Regeneration keeps the administrator's session, yet every old unused
    // code stops working immediately; only the fresh set signs in.
    await page.getByRole("button", { name: "Sign out" }).click();
    await expect(page.getByRole("heading", { name: "Welcome back." })).toBeVisible();
    await page.locator("#operator-username").fill(viewerName);
    await page.locator("#admin-password").fill(viewerPassword);
    await page.getByRole("button", { name: "Use a recovery code instead" }).click();
    await page.locator("#operator-recovery-code").fill(recoveryCodes[2]);
    await page.getByRole("button", { name: "Unlock dashboard" }).click();
    await expect(page.getByRole("alert")).toHaveText("That recovery code was not accepted or was already used.");
    expect(await sessionCookiePresent()).toBe(false);
    await page.locator("#operator-recovery-code").fill(regeneratedCodes[0]);
    await page.getByRole("button", { name: "Unlock dashboard" }).click();
    await expect(page.getByRole("heading", { name: "Your relay, at a glance." })).toBeVisible();
    await expect(page.locator(".admin-chip small")).toHaveText(viewerName);
    await page.getByRole("button", { name: "Sign out" }).click();
    await expect(page.getByRole("heading", { name: "Welcome back." })).toBeVisible();

    // The primary administrator signs back in with the password alone and
    // turns the factor off; the remaining unused codes disappear with it.
    await page.locator("#admin-password").fill(password);
    await page.getByRole("button", { name: "Unlock dashboard" }).click();
    await expect(page.getByRole("heading", { name: "Your relay, at a glance." })).toBeVisible();
    await primaryNav.getByRole("button", { name: "Operators", exact: true }).click();
    await expect(page.getByRole("heading", { name: "Operators", exact: true })).toBeVisible();
    await viewerRow.getByRole("button", { name: `Two-factor authentication — ${viewerName}` }).click();
    dialog = page.getByRole("dialog");
    await expect(dialog.getByRole("heading", { name: "Two-factor authentication is on" })).toBeVisible();
    await expect(dialog).toContainText("9 unused recovery codes remain");
    await expect(dialog).not.toContainText(secret);
    for (const code of [...recoveryCodes, ...regeneratedCodes]) await expect(dialog).not.toContainText(code);
    await dialog.getByRole("button", { name: "Turn off two-factor" }).click();
    await expect(dialog).toHaveCount(0);
    await expect(viewerRow.locator(".totp-badge")).toHaveCount(0);

    // Audit and list APIs expose metadata only, never the setup key.
    const auditCheck = await page.evaluate(async () => {
      const read = async path => {
        const response = await fetch(path, {
          credentials: "same-origin", cache: "no-store", headers: { "X-LC-Request": "dashboard" }
        });
        return { status: response.status, text: await response.text() };
      };
      return { audit: await read("/api/audit"), authAudit: await read("/api/auth-audit"), operators: await read("/api/operators") };
    });
    expect(auditCheck.audit.status).toBe(200);
    expect(auditCheck.authAudit.status).toBe(200);
    expect(auditCheck.operators.status).toBe(200);
    const auditData = JSON.parse(auditCheck.audit.text);
    const actions = auditData.events.map(event => event.action);
    for (const action of ["operator.totp_begin", "operator.totp_confirm", "operator.totp_recovery_regenerate", "operator.totp_disable"]) {
      expect(actions).toContain(action);
    }
    for (const text of [auditCheck.audit.text, auditCheck.authAudit.text, auditCheck.operators.text]) {
      expect(text).not.toContain(secret);
      expect(text).not.toContain("totp_secret");
      expect(text).not.toContain("totp_recovery_hashes");
      expect(text).not.toContain("totp_recovery_salt");
      expect(text).not.toContain(password);
      expect(text).not.toContain(viewerPassword);
      for (const code of [...recoveryCodes, ...regeneratedCodes]) expect(text).not.toContain(code);
    }
    const listed = JSON.parse(auditCheck.operators.text).operators.find(item => item.name === viewerName);
    expect(listed).toMatchObject({ name: viewerName, role: "viewer", totp_enabled: false, totp_recovery_remaining: 0 });
    const authEvents = JSON.parse(auditCheck.authAudit.text).events.filter(event => event.name === viewerName);
    expect(authEvents.filter(event => event.outcome === "failure" && event.status === 401)).toHaveLength(6);
    // Five named-account sign-ins have succeeded so far; the sixth is the
    // password-only sign-in after turning the factor off, asserted below.
    expect(authEvents.filter(event => event.outcome === "success" && event.status === 200)).toHaveLength(5);

    await primaryNav.getByRole("button", { name: "Audit trail", exact: true }).click();
    await expect(page.getByRole("heading", { name: "Audit trail", exact: true })).toBeVisible();
    const auditPage = page.locator(".audit-page");
    for (const label of ["Start two-factor enrolment", "Enable two-factor authentication", "Regenerate two-factor recovery codes", "Disable two-factor authentication"]) {
      await expect(auditPage).toContainText(label);
    }
    await expect(auditPage).not.toContainText(secret);
    for (const code of [...recoveryCodes, ...regeneratedCodes]) await expect(auditPage).not.toContainText(code);
    await expect(page.locator('[data-auth-audit-section="sign-ins"]')).toBeVisible();

    // Turning the factor off restores password-only sign-in for that account.
    await page.getByRole("button", { name: "Sign out" }).click();
    await expect(page.getByRole("heading", { name: "Welcome back." })).toBeVisible();
    await page.locator("#operator-username").fill(viewerName);
    await page.locator("#admin-password").fill(viewerPassword);
    await expect(page.locator("#operator-totp")).toBeVisible();
    await page.getByRole("button", { name: "Unlock dashboard" }).click();
    await expect(page.getByRole("heading", { name: "Your relay, at a glance." })).toBeVisible();
    await expect(page.locator(".admin-chip small")).toHaveText(viewerName);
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
