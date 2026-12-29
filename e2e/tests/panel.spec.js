import { test, expect, request as playwrightRequest } from "@playwright/test";
import { execFileSync } from "node:child_process";
import { readFileSync } from "node:fs";
import { baseURL } from "../playwright.config.js";

const password = process.env.E2E_ADMIN_PASSWORD || "E2E-correct-horse-battery-staple-2026";
const expectedVersion = process.env.E2E_EXPECTED_VERSION || "";
const expectedProfile = process.env.E2E_EXPECTED_PROFILE || "root";
if (!["root", "rootless"].includes(expectedProfile)) throw new Error(`Unknown E2E_EXPECTED_PROFILE: ${expectedProfile}`);
const expectedProfileLabel = expectedProfile === "root" ? "Root-assisted" : "Rootless user";
const zipMembers = ["README.txt", "ca.pem", "client.json", "client.key"];

function inspectZip(archivePath) {
  expect(archivePath).toBeTruthy();
  const bytes = readFileSync(archivePath);
  expect(bytes.length).toBeGreaterThan(500);
  expect(bytes.subarray(0, 2).toString("ascii")).toBe("PK");
  const listing = execFileSync("python3", [
    "-c",
    "import sys, zipfile; print('\\n'.join(zipfile.ZipFile(sys.argv[1]).namelist()))",
    archivePath
  ], { encoding: "utf8" }).trim().split(/\r?\n/).sort();
  expect(listing).toEqual(zipMembers);
}

async function downloadZip(page, trigger) {
  const [download] = await Promise.all([
    page.waitForEvent("download"),
    trigger.click()
  ]);
  expect(download.suggestedFilename()).toMatch(/^lc-[A-Za-z0-9-]{12}\.zip$/);
  inspectZip(await download.path());
  return download;
}

test("default-installed relay: real browser setup, identity lifecycle, bundle, carrier, auth and cleanup boundary", async ({ page }) => {
  const jsErrors = [];
  const serverErrors = [];
  page.on("pageerror", error => jsErrors.push(String(error)));
  page.on("console", message => {
    if (message.type() === "error" && !message.text().includes("Failed to load resource")) {
      jsErrors.push(message.text());
    }
  });
  page.on("response", response => {
    if (response.status() >= 500) serverErrors.push(`${response.status()} ${response.url()}`);
  });

  // Anonymous access to the private control-plane API is rejected.
  const anonymous = await playwrightRequest.newContext({ baseURL });
  const denied = await anonymous.get("/api/overview");
  expect(denied.status()).toBe(401);
  await anonymous.dispose();

  await page.goto("/");
  await expect(page.getByRole("heading", { name: "Create your control plane." })).toBeVisible();
  await expect(page.locator("#admin-password")).toHaveAttribute("type", "password");

  // Browser-side validation happens before setup can initialize the relay.
  await page.locator("#admin-password").fill("short");
  await page.locator("#confirm-password").fill("short");
  await page.getByRole("button", { name: "Initialize dashboard" }).click();
  await expect(page.getByRole("alert")).toHaveText("Use at least 10 characters.");
  await page.locator("#admin-password").fill(password);
  await page.locator("#confirm-password").fill("a different long password");
  await page.getByRole("button", { name: "Initialize dashboard" }).click();
  await expect(page.getByRole("alert")).toHaveText("The passwords do not match.");

  await page.locator("#confirm-password").fill(password);
  await page.getByRole("button", { name: "Initialize dashboard" }).click();
  await expect(page.getByRole("heading", { name: "Your relay, at a glance." })).toBeVisible();
  await expect(page.locator(".endpoint-card .soft-badge")).toContainText("HTTPS / TLS 1.3");
  if (expectedVersion) await expect(page.locator(".runtime-strip")).toContainText(expectedVersion);
  await expect(page.locator(".runtime-strip")).toContainText(expectedProfileLabel);

  // The HttpOnly administrator session survives a real browser reload.
  await page.reload();
  await expect(page.getByRole("heading", { name: "Your relay, at a glance." })).toBeVisible();
  await page.getByRole("navigation", { name: "Primary" }).getByRole("button", { name: "Clients", exact: true }).click();
  await expect(page.getByRole("heading", { name: "Client identities" })).toBeVisible();
  await expect(page.getByRole("heading", { name: "No identities yet" })).toBeVisible();

  // Issue a real Ed25519 client identity and download its deliverable in Chromium.
  await page.getByRole("button", { name: "New client", exact: true }).click();
  let dialog = page.getByRole("dialog");
  await expect(dialog.getByRole("heading", { name: "Issue a new identity" })).toBeVisible();
  await page.locator("#client-name").fill("E2E laptop");
  await dialog.getByRole("button", { name: "Generate identity" }).click();
  await expect(dialog.getByRole("heading", { name: "Identity ready." })).toBeVisible();
  let secretCodes = dialog.locator(".secret-field code");
  const firstId = (await secretCodes.nth(0).textContent()).trim();
  const firstSeed = (await secretCodes.nth(1).textContent()).trim();
  expect(firstId.length).toBeGreaterThan(16);
  expect(firstSeed.length).toBeGreaterThan(16);
  await downloadZip(page, dialog.getByRole("button", { name: "Download .zip bundle" }));
  await dialog.getByRole("button", { name: "Done", exact: true }).click();

  let laptop = page.getByRole("row", { name: /E2E laptop/ });
  await expect(laptop).toBeVisible();
  await expect(laptop.getByRole("switch")).toHaveAttribute("aria-checked", "true");
  await expect(laptop.locator(".limit-badge")).toHaveText("Unlimited");
  await expect(laptop.locator(".expiry-note")).toHaveText("No expiry");

  // Access policy is edited in the browser, validated before the request, and
  // survives a full reload. Leave the row paused/online behavior below intact.
  await laptop.getByRole("button", { name: "Access settings — E2E laptop" }).click();
  dialog = page.getByRole("dialog");
  await expect(dialog.getByRole("heading", { name: "Access limits" })).toBeVisible();
  await expect(dialog.getByLabel("Concurrent session limit", { exact: true })).toHaveValue("");
  await expect(dialog.getByLabel("Access expires", { exact: true })).toHaveValue("");
  await expect(dialog.getByRole("button", { name: "Apply access limits", exact: true })).toBeDisabled();
  await dialog.getByLabel("Concurrent session limit", { exact: true }).fill("65");
  await dialog.getByRole("button", { name: "Apply access limits", exact: true }).click();
  await expect(dialog.getByRole("alert")).toHaveText("Enter a whole number from 0 to 64, or leave blank for unlimited.");
  await dialog.getByLabel("Concurrent session limit", { exact: true }).fill("2");
  await dialog.getByLabel("Access expires", { exact: true }).fill("2035-01-02T03:04");
  await dialog.getByRole("button", { name: "Apply access limits", exact: true }).click();
  await expect(dialog).toHaveCount(0);
  await expect(laptop.locator(".limit-badge")).toHaveText("2 sessions");
  await expect(laptop.locator(".expiry-note")).toContainText("Until");
  await expect(laptop.locator(".expiry-note")).toContainText("2035");
  await page.reload();
  await expect(page.getByRole("heading", { name: "Your relay, at a glance." })).toBeVisible();
  await page.getByRole("navigation", { name: "Primary" }).getByRole("button", { name: "Clients", exact: true }).click();
  await expect(page.getByRole("heading", { name: "Client identities" })).toBeVisible();
  await expect(laptop.locator(".limit-badge")).toHaveText("2 sessions");
  await expect(laptop.locator(".expiry-note")).toContainText("2035");
  await laptop.getByRole("button", { name: "Access settings — E2E laptop" }).click();
  dialog = page.getByRole("dialog");
  await expect(dialog.getByLabel("Concurrent session limit", { exact: true })).toHaveValue("2");
  await expect(dialog.getByLabel("Access expires", { exact: true })).toHaveValue("2035-01-02T03:04");
  await dialog.getByRole("button", { name: "Cancel", exact: true }).click();
  await expect(dialog).toHaveCount(0);
  // Pause and resume are applied by the browser without a reload.
  await laptop.getByRole("switch").click();
  await expect(laptop.getByRole("switch")).toHaveAttribute("aria-checked", "false");
  await expect(laptop.getByText("Paused", { exact: true })).toBeVisible();
  await laptop.getByRole("switch").click();
  await expect(laptop.getByRole("switch")).toHaveAttribute("aria-checked", "true");
  await downloadZip(page, laptop.getByRole("button", { name: /Download bundle/ }));

  // Rotation changes both public ID and private seed; the new deliverable parses.
  await laptop.getByRole("button", { name: "Rotate identity — E2E laptop" }).click();
  dialog = page.getByRole("dialog");
  await expect(dialog.getByRole("heading", { name: "Rotate this identity?" })).toBeVisible();
  await dialog.getByRole("button", { name: "Rotate & reissue" }).click();
  await expect(dialog.getByRole("heading", { name: "Identity rotated." })).toBeVisible();
  secretCodes = dialog.locator(".secret-field code");
  const rotatedId = (await secretCodes.nth(0).textContent()).trim();
  const rotatedSeed = (await secretCodes.nth(1).textContent()).trim();
  expect(rotatedId).not.toBe(firstId);
  expect(rotatedSeed).not.toBe(firstSeed);
  await downloadZip(page, dialog.getByRole("button", { name: "Download .zip bundle" }));
  await dialog.getByRole("button", { name: "Done", exact: true }).click();
  // Rotation issues new credentials without discarding or resetting access policy.
  await expect(laptop.locator(".limit-badge")).toHaveText("2 sessions");
  await expect(laptop.locator(".expiry-note")).toContainText("2035");

  // A past expiry is accepted immediately: the enabled identity becomes Expired.
  // Clearing the date and limit restores unlimited, non-expiring access.
  await laptop.getByRole("button", { name: "Access settings — E2E laptop" }).click();
  dialog = page.getByRole("dialog");
  await expect(dialog.getByLabel("Concurrent session limit", { exact: true })).toHaveValue("2");
  await expect(dialog.getByLabel("Access expires", { exact: true })).toHaveValue("2035-01-02T03:04");
  await dialog.getByLabel("Access expires", { exact: true }).fill("2020-01-02T03:04");
  await dialog.getByRole("button", { name: "Apply access limits", exact: true }).click();
  await expect(dialog).toHaveCount(0);
  await expect(laptop.locator(".status-cell")).toContainText("Expired");
  await expect(laptop.locator(".expiry-note")).toContainText("Expired");
  await expect(laptop.getByRole("switch")).toHaveAttribute("aria-checked", "true");
  await laptop.getByRole("button", { name: "Access settings — E2E laptop" }).click();
  dialog = page.getByRole("dialog");
  await expect(dialog.getByLabel("Access expires", { exact: true })).toHaveValue("2020-01-02T03:04");
  await dialog.getByLabel("Concurrent session limit", { exact: true }).fill("");
  await dialog.getByLabel("Access expires", { exact: true }).fill("");
  await dialog.getByRole("button", { name: "Apply access limits", exact: true }).click();
  await expect(dialog).toHaveCount(0);
  await expect(laptop.locator(".limit-badge")).toHaveText("Unlimited");
  await expect(laptop.locator(".expiry-note")).toHaveText("No expiry");
  await expect(laptop.locator(".status-cell")).not.toContainText("Expired");

  // A second identity exercises search, status filter, revocation and deletion.
  await page.getByRole("button", { name: "New client", exact: true }).click();
  dialog = page.getByRole("dialog");
  await page.locator("#client-name").fill("E2E phone");
  await dialog.getByRole("button", { name: "Generate identity" }).click();
  await expect(dialog.getByRole("heading", { name: "Identity ready." })).toBeVisible();
  await dialog.getByRole("button", { name: "Done", exact: true }).click();
  const laptopRow = page.getByRole("row", { name: /E2E laptop/ });
  const phone = page.getByRole("row", { name: /E2E phone/ });
  await expect(laptopRow).toBeVisible();
  await expect(phone).toBeVisible();
  await phone.getByRole("switch").click();
  await expect(phone.getByRole("switch")).toHaveAttribute("aria-checked", "false");

  const search = page.getByRole("textbox", { name: "Search by name or identity…" });
  await search.fill("phone");
  await expect(phone).toBeVisible();
  await expect(laptopRow).toHaveCount(0);
  await search.fill("");
  await page.getByRole("tab", { name: /^Paused/ }).click();
  await expect(phone).toBeVisible();
  await expect(laptopRow).toHaveCount(0);
  await page.getByRole("tab", { name: /^Enabled/ }).click();
  await expect(laptopRow).toBeVisible();
  await expect(phone).toHaveCount(0);
  await page.getByRole("tab", { name: /^All/ }).click();
  await expect(phone).toBeVisible();

  await phone.getByRole("button", { name: "Delete client — E2E phone" }).click();
  dialog = page.getByRole("dialog");
  await expect(dialog.getByRole("heading", { name: "Revoke this client?" })).toBeVisible();
  await dialog.getByRole("button", { name: "Delete permanently" }).click();
  await expect(phone).toHaveCount(0);
  await expect(laptopRow).toBeVisible();

  // Apply carrier/fingerprint/shaping through the dashboard and prove persistence.
  await page.getByRole("navigation", { name: "Primary" }).getByRole("button", { name: "Overview", exact: true }).click();
  const transport = page.locator("form.transport-form");
  await transport.getByRole("radio", { name: /gRPC/ }).click();
  const pathInput = transport.locator("input.mono-value").nth(0);
  await pathInput.fill("/e2e-acceptance");
  await transport.locator("select.transport-select").selectOption("firefox");
  const numberInputs = transport.locator('input[type="number"]');
  await numberInputs.nth(0).fill("3");
  await numberInputs.nth(1).fill("500");
  await transport.getByRole("button", { name: "Apply carrier" }).click();
  await expect(transport.getByRole("status")).toContainText("Transport settings applied.");
  await expect(page.locator(".endpoint-card .soft-badge")).toContainText("gRPC / TLS 1.3");
  await page.reload();
  await expect(page.locator(".endpoint-card .soft-badge")).toContainText("gRPC / TLS 1.3");
  const persisted = page.locator("form.transport-form");
  await expect(persisted.getByRole("radio", { name: /gRPC/ })).toHaveAttribute("aria-checked", "true");
  await expect(persisted.locator("input.mono-value").nth(0)).toHaveValue("/e2e-acceptance");
  await expect(persisted.locator("select.transport-select")).toHaveValue("firefox");
  await expect(persisted.locator('input[type="number"]').nth(0)).toHaveValue("3");
  await expect(persisted.locator('input[type="number"]').nth(1)).toHaveValue("500");

  // Lifecycle webhook settings: write-only URL, explicit enablement, persistence
  // and removal. No external destination is contacted by this UI scenario.
  const notify = page.locator("section.notifications-card");
  await expect(notify.getByRole("heading", { name: "Lifecycle webhooks" })).toBeVisible();
  await expect(notify.locator(".soft-badge")).toHaveText("DELIVERY OFF");
  const notifySwitch = notify.getByRole("switch", { name: "Enable webhook delivery" });
  const notifyURL = notify.getByLabel("Webhook URL", { exact: true });
  const notifySave = notify.getByRole("button", { name: "Save notification settings", exact: true });
  const notifyTest = notify.getByRole("button", { name: "Send test event", exact: true });
  await expect(notifySwitch).toHaveAttribute("aria-checked", "false");
  await expect(notifyURL).toHaveAttribute("type", "password");
  await expect(notify.getByText("No destination configured", { exact: true })).toBeVisible();
  await expect(notifySave).toBeDisabled();
  await expect(notifyTest).toBeDisabled();

  await notifySwitch.click();
  await expect(notifySwitch).toHaveAttribute("aria-checked", "true");
  await expect(notify.getByText("Unsaved notification changes", { exact: true })).toBeVisible();
  await notifyURL.fill("http://insecure.example.test/hook");
  await notifySave.click();
  await expect(notify.getByRole("alert")).toContainText("Enter an HTTPS webhook URL");
  await expect(notify.locator(".soft-badge")).toHaveText("DELIVERY OFF");

  const webhookToken = "e2e-secret-token-987654";
  await notifyURL.fill(`https://hooks.example.test/services/e2e?token=${webhookToken}`);
  await notifySave.click();
  await expect(notify.getByRole("status")).toContainText("Notification settings saved.");
  await expect(notify.locator(".soft-badge")).toHaveText("DELIVERY ENABLED");
  await expect(notify.locator(".notify-endpoint")).toHaveText("https://hooks.example.test/…");
  await expect(notifyURL).toHaveValue("");
  await expect(notifyURL).toHaveAttribute("placeholder", "Leave blank to keep the stored URL");
  await expect(notify).not.toContainText(webhookToken);
  await expect(notify.getByRole("button", { name: "Send test event", exact: true })).toBeEnabled();
  await expect(notify.getByRole("button", { name: "Remove URL", exact: true })).toBeVisible();

  await page.reload();
  const persistedNotify = page.locator("section.notifications-card");
  await expect(persistedNotify.getByRole("heading", { name: "Lifecycle webhooks" })).toBeVisible();
  await expect(persistedNotify.locator(".soft-badge")).toHaveText("DELIVERY ENABLED");
  await expect(persistedNotify.locator(".notify-endpoint")).toHaveText("https://hooks.example.test/…");
  await expect(persistedNotify.getByLabel("Webhook URL", { exact: true })).toHaveValue("");
  await expect(persistedNotify).not.toContainText(webhookToken);
  await persistedNotify.getByRole("switch", { name: "Enable webhook delivery" }).click();
  await expect(persistedNotify.getByRole("button", { name: "Send test event", exact: true })).toBeDisabled();
  await persistedNotify.getByRole("button", { name: "Save notification settings", exact: true }).click();
  await expect(persistedNotify.getByRole("status")).toContainText("Notification settings saved.");
  await expect(persistedNotify.locator(".soft-badge")).toHaveText("DELIVERY OFF");
  await expect(persistedNotify.locator(".notify-endpoint")).toHaveText("https://hooks.example.test/…");
  await persistedNotify.getByRole("button", { name: "Remove URL", exact: true }).click();
  await expect(persistedNotify.getByRole("status")).toContainText("Webhook destination removed and delivery disabled.");
  await expect(persistedNotify.getByText("No destination configured", { exact: true })).toBeVisible();
  await expect(persistedNotify.getByRole("button", { name: "Send test event", exact: true })).toBeDisabled();

  // Onboarding page and clipboard command.
  await page.getByRole("navigation", { name: "Primary" }).getByRole("button", { name: "Connect", exact: true }).click();
  await expect(page.getByRole("heading", { name: "Three steps to private access." })).toBeVisible();
  await page.getByRole("button", { name: "Copy command" }).click();
  await expect.poll(() => page.evaluate(() => navigator.clipboard.readText())).toBe("lc client --config client.json");

  // Logout invalidates the session; wrong password is rejected; valid login works.
  await page.getByRole("button", { name: "Sign out" }).click();
  await expect(page.getByRole("heading", { name: "Welcome back." })).toBeVisible();
  await page.locator("#admin-password").fill("definitely-the-wrong-password");
  await page.getByRole("button", { name: "Unlock dashboard" }).click();
  await expect(page.getByRole("alert")).toHaveText("Unable to sign in right now.");
  await page.locator("#admin-password").fill(password);
  await page.getByRole("button", { name: "Unlock dashboard" }).click();
  await expect(page.getByRole("heading", { name: "Your relay, at a glance." })).toBeVisible();

  expect(jsErrors, `uncaught browser errors: ${jsErrors.join(" | ")}`).toEqual([]);
  expect(serverErrors, `unexpected 5xx responses: ${serverErrors.join(" | ")}`).toEqual([]);
});
