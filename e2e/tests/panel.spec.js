import { test, expect, request as playwrightRequest } from "@playwright/test";
import { execFileSync, spawn } from "node:child_process";
import { existsSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { createConnection, createServer } from "node:net";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { baseURL } from "../playwright.config.js";

const password = process.env.E2E_ADMIN_PASSWORD || "E2E-correct-horse-battery-staple-2026";
const expectedVersion = process.env.E2E_EXPECTED_VERSION || "";
const expectedProfile = process.env.E2E_EXPECTED_PROFILE || "root";
if (!["root", "rootless"].includes(expectedProfile)) throw new Error(`Unknown E2E_EXPECTED_PROFILE: ${expectedProfile}`);
const expectedProfileLabel = expectedProfile === "root" ? "Root-assisted" : "Rootless user";
const zipMembers = ["README.txt", "ca.pem", "client.json", "client.key"];
const lcBinary = process.env.E2E_LC_BINARY || (expectedProfile === "root"
  ? "/usr/local/bin/lc"
  : join(process.env.HOME || "", ".local", "bin", "lc"));
if (!existsSync(lcBinary)) throw new Error(`Installed lc client not found at ${lcBinary}; set E2E_LC_BINARY`);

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

function unpackClient(archivePath, directory) {
  execFileSync("python3", [
    "-c",
    "import sys, zipfile; zipfile.ZipFile(sys.argv[1]).extractall(sys.argv[2])",
    archivePath, directory
  ]);
}

function delay(milliseconds) {
  return new Promise(resolve => setTimeout(resolve, milliseconds));
}

async function freeLoopbackPort() {
  return await new Promise((resolve, reject) => {
    const probe = createServer();
    probe.once("error", reject);
    probe.listen(0, "127.0.0.1", () => {
      const { port } = probe.address();
      probe.close(error => error ? reject(error) : resolve(port));
    });
  });
}

async function startEchoServer() {
  const sockets = new Set();
  const server = createServer(socket => {
    sockets.add(socket);
    socket.on("data", chunk => {
      if (!socket.destroyed) socket.write(chunk);
    });
    socket.on("close", () => sockets.delete(socket));
    socket.on("error", () => {});
  });
  await new Promise((resolve, reject) => {
    server.once("error", reject);
    server.listen(0, "127.0.0.1", resolve);
  });
  return {
    port: server.address().port,
    async close() {
      for (const socket of sockets) socket.destroy();
      await new Promise(resolve => server.close(resolve));
    }
  };
}

function socketReader(socket, clientOutput = () => "") {
  let buffered = Buffer.alloc(0);
  let wake = null;
  let failure = null;
  let closed = false;
  const notify = () => {
    const ready = wake;
    wake = null;
    if (ready) ready();
  };
  socket.on("data", chunk => {
    buffered = Buffer.concat([buffered, chunk]);
    notify();
  });
  socket.on("error", error => {
    failure ||= error;
    notify();
  });
  socket.on("close", () => {
    closed = true;
    notify();
  });
  return async function readExactly(length) {
    const deadline = Date.now() + 20_000;
    while (buffered.length < length) {
      if (failure) throw failure;
      if (closed) throw new Error(`SOCKS connection closed with ${buffered.length}/${length} bytes`);
      const remaining = deadline - Date.now();
      if (remaining <= 0) throw new Error(`timed out reading ${length} SOCKS bytes`);
      await new Promise((resolve, reject) => {
        const timer = setTimeout(() => {
          if (wake === ready) wake = null;
          reject(new Error(`timed out reading ${length} SOCKS bytes (${buffered.length} buffered; lc output: ${clientOutput()})`));
        }, remaining);
        function ready() {
          clearTimeout(timer);
          resolve();
        }
        wake = ready;
      });
    }
    const result = buffered.subarray(0, length);
    buffered = buffered.subarray(length);
    return result;
  };
}

async function socksEcho(proxyPort, targetPort, payload, clientOutput = () => "") {
  const socket = createConnection({ host: "127.0.0.1", port: proxyPort });
  try {
    const read = socketReader(socket, clientOutput);
    await new Promise((resolve, reject) => {
      socket.once("connect", resolve);
      socket.once("error", reject);
    });
    socket.write(Buffer.from([5, 1, 0]));
    expect([...await read(2)]).toEqual([5, 0]);
    const portBytes = Buffer.alloc(2);
    portBytes.writeUInt16BE(targetPort);
    socket.write(Buffer.concat([Buffer.from([5, 1, 0, 1, 127, 0, 0, 1]), portBytes]));
    const reply = await read(4);
    expect([...reply.subarray(0, 2)]).toEqual([5, 0]);
    if (reply[3] === 1) await read(6);
    else if (reply[3] === 4) await read(18);
    else if (reply[3] === 3) await read((await read(1))[0] + 2);
    else throw new Error(`unknown SOCKS reply address type ${reply[3]}`);
    await new Promise((resolve, reject) => socket.write(payload, error => error ? reject(error) : resolve()));
    const echoed = await read(payload.length);
    expect(echoed.equals(payload)).toBe(true);
  } finally {
    socket.destroy();
  }
}

async function waitForProxy(port, child, processLog) {
  const deadline = Date.now() + 20_000;
  while (Date.now() < deadline) {
    if (child.exitCode !== null || child.signalCode !== null) {
      throw new Error(`lc client exited before its SOCKS proxy was ready: ${processLog()}`);
    }
    try {
      await new Promise((resolve, reject) => {
        const socket = createConnection({ host: "127.0.0.1", port });
        socket.once("connect", () => { socket.destroy(); resolve(); });
        socket.once("error", reject);
      });
      return;
    } catch {
      await delay(100);
    }
  }
  throw new Error(`lc client SOCKS proxy did not listen on ${port}: ${processLog()}`);
}

async function stopClient(child) {
  if (child.exitCode !== null || child.signalCode !== null) return;
  const exited = new Promise(resolve => child.once("exit", resolve));
  child.kill("SIGTERM");
  const stopped = await Promise.race([exited.then(() => true), delay(5_000).then(() => false)]);
  if (!stopped && child.exitCode === null && child.signalCode === null) {
    child.kill("SIGKILL");
    await Promise.race([exited, delay(2_000)]);
  }
}

test("default-installed relay: real browser setup, identity lifecycle, bundle, carrier, measured traffic, auth and cleanup boundary", async ({ page }) => {
  test.setTimeout(120_000);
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
  const quotaInput = dialog.getByLabel("Payload quota (GiB)", { exact: true });
  await expect(quotaInput).toHaveValue("");
  await expect(dialog.locator(".access-quota-state")).toHaveText("No quota configured");
  await expect(laptop.locator(".quota-line")).toHaveCount(0);
  await expect(laptop.locator(".rate-line")).toHaveCount(0);
  await expect(dialog.getByRole("button", { name: "Apply access limits", exact: true })).toBeDisabled();
  await dialog.getByLabel("Concurrent session limit", { exact: true }).fill("65");
  await dialog.getByRole("button", { name: "Apply access limits", exact: true }).click();
  await expect(dialog.getByRole("alert")).toHaveText("Enter a whole number from 0 to 64, or leave blank for unlimited.");
  await dialog.getByLabel("Concurrent session limit", { exact: true }).fill("2");
  await dialog.getByLabel("Access expires", { exact: true }).fill("2035-01-02T03:04");
  // Validate decimal precision and the UI ceiling before accepting a real
  // quota. 0.0001 GiB = 107374 bytes, comfortably above the 64 KiB echo below.
  await quotaInput.fill("0.0000001");
  await dialog.getByRole("button", { name: "Apply access limits", exact: true }).click();
  await expect(dialog.getByRole("alert")).toHaveText("Enter a GiB amount from 0 to 1,048,576 with up to six decimal places, or leave it blank for unlimited.");
  await quotaInput.fill("1048577");
  await dialog.getByRole("button", { name: "Apply access limits", exact: true }).click();
  await expect(dialog.getByRole("alert")).toHaveText("Enter a GiB amount from 0 to 1,048,576 with up to six decimal places, or leave it blank for unlimited.");
  await quotaInput.fill("0.000100");
  // Rate caps are independent of the quota. Reject precision and ceilings
  // before accepting 0.015625 MiB/s = 16 KiB/s for the real paced echo below.
  const rateInput = dialog.getByLabel("Payload rate cap (MiB/s)", { exact: true });
  await expect(rateInput).toHaveValue("");
  await rateInput.fill("0.0000001");
  await dialog.getByRole("button", { name: "Apply access limits", exact: true }).click();
  await expect(dialog.getByRole("alert")).toHaveText("Enter a rate from 0 to 1,048,576 MiB/s with up to six decimal places, or leave it blank for unlimited.");
  await rateInput.fill("1048577");
  await dialog.getByRole("button", { name: "Apply access limits", exact: true }).click();
  await expect(dialog.getByRole("alert")).toHaveText("Enter a rate from 0 to 1,048,576 MiB/s with up to six decimal places, or leave it blank for unlimited.");
  await rateInput.fill("0.015625");
  await dialog.getByRole("button", { name: "Apply access limits", exact: true }).click();
  await expect(dialog).toHaveCount(0);
  await expect(laptop.locator(".limit-badge")).toHaveText("2 sessions");
  await expect(laptop.locator(".expiry-note")).toContainText("Until");
  await expect(laptop.locator(".expiry-note")).toContainText("2035");
  await expect(laptop.locator(".quota-meter")).toHaveAttribute("aria-valuenow", "0");
  await expect(laptop.locator(".quota-meter")).toHaveAttribute("aria-valuetext", "0 B / 104.9 KB");
  await expect(laptop.locator(".rate-line")).toContainText("Rate cap");
  await expect(laptop.locator(".rate-line")).toContainText("16 KB/s");
  await expect(laptop.locator(".rate-line")).toHaveAttribute("aria-label", "Rate cap 16 KB/s");
  await page.reload();
  await expect(page.getByRole("heading", { name: "Your relay, at a glance." })).toBeVisible();
  await page.getByRole("navigation", { name: "Primary" }).getByRole("button", { name: "Clients", exact: true }).click();
  await expect(page.getByRole("heading", { name: "Client identities" })).toBeVisible();
  await expect(laptop.locator(".limit-badge")).toHaveText("2 sessions");
  await expect(laptop.locator(".expiry-note")).toContainText("2035");
  await expect(laptop.locator(".rate-line")).toContainText("16 KB/s");
  await laptop.getByRole("button", { name: "Access settings — E2E laptop" }).click();
  dialog = page.getByRole("dialog");
  await expect(dialog.getByLabel("Concurrent session limit", { exact: true })).toHaveValue("2");
  await expect(dialog.getByLabel("Access expires", { exact: true })).toHaveValue("2035-01-02T03:04");
  await expect(dialog.getByLabel("Payload quota (GiB)", { exact: true })).toHaveValue("0.0001");
  await expect(dialog.getByLabel("Payload rate cap (MiB/s)", { exact: true })).toHaveValue("0.015625");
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
  await expect(laptop.locator(".quota-meter")).toHaveAttribute("aria-valuetext", "0 B / 104.9 KB");
  await expect(laptop.locator(".rate-line")).toContainText("16 KB/s");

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
  // Exercise the experimental QUIC packet envelope in the real dashboard:
  // first reject a short shared secret client-side, then persist a valid one.
  await transport.getByRole("radio", { name: /QUIC/ }).click();
  const packetEnvelope = transport.locator("select.quic-packet-select");
  const packetSecret = transport.locator("input.quic-packet-password");
  await expect(packetEnvelope).toBeVisible();
  await expect(packetEnvelope).toHaveValue("none");
  await expect(packetSecret).toBeDisabled();
  await packetEnvelope.selectOption("salamander");
  await expect(packetSecret).toBeEnabled();
  await packetSecret.fill("too-short");
  await transport.getByRole("button", { name: "Apply carrier" }).click();
  await expect(transport.getByRole("alert")).toContainText("16–128 UTF-8 bytes");
  const quicSecret = "e2e-quic-envelope-shared-secret-2026";
  await packetSecret.fill(quicSecret);
  await transport.getByRole("button", { name: "Apply carrier" }).click();
  await expect(transport.getByRole("status")).toContainText("Enabling, disabling or changing the QUIC packet envelope closes old QUIC sessions");
  await expect(transport.getByRole("alert")).toHaveCount(0);
  await expect(page.locator(".endpoint-card .soft-badge")).toContainText("QUIC / TLS 1.3");
  await page.reload();
  const persistedEnvelope = page.locator("form.transport-form");
  await expect(persistedEnvelope.getByRole("radio", { name: /QUIC/ })).toHaveAttribute("aria-checked", "true");
  await expect(persistedEnvelope.locator("select.quic-packet-select")).toHaveValue("salamander");
  await expect(persistedEnvelope.locator("input.quic-packet-password")).toHaveValue(quicSecret);
  await expect(persistedEnvelope.locator(".transport-dirty")).toHaveCount(0);
  // The opt-in native profile has a different PSK length range and no AEAD
  // claim. Prove both the client-side boundary and persistence through reload.
  await persistedEnvelope.locator("select.quic-packet-select").selectOption({ label: "Salamander native (salt XOR)" });
  const nativeSecret = persistedEnvelope.locator("input.quic-packet-password");
  await expect(nativeSecret).toBeEnabled();
  await expect(nativeSecret).toHaveAttribute("placeholder", "4–1024 bytes; shared PSK on both peers");
  await expect(persistedEnvelope.locator(".quic-packet-fieldset")).toContainText("There is no authentication tag or random padding");
  await nativeSecret.fill("k3y");
  await persistedEnvelope.getByRole("button", { name: "Apply carrier" }).click();
  await expect(persistedEnvelope.getByRole("alert")).toContainText("4–1024 UTF-8 bytes");
  await nativeSecret.fill("k3y!");
  await persistedEnvelope.getByRole("button", { name: "Apply carrier" }).click();
  await expect(persistedEnvelope.getByRole("status")).toContainText("Enabling, disabling or changing the QUIC packet envelope closes old QUIC sessions");
  await expect(persistedEnvelope.getByRole("alert")).toHaveCount(0);
  await page.reload();
  const persistedNative = page.locator("form.transport-form");
  await expect(persistedNative.locator("select.quic-packet-select")).toHaveValue("salamander-native");
  await expect(persistedNative.locator("input.quic-packet-password")).toHaveValue("k3y!");
  await expect(persistedNative.locator(".transport-dirty")).toHaveCount(0);
  // Native datagrams and the optional LC1F fragment threshold round-trip
  // through the real form. The invalid threshold is rejected client-side;
  // saving a valid one must not silently drop it on the next apply/reload.
  const nativeDatagrams = persistedNative.locator("input.quic-datagram-toggle");
  const fragmentSize = persistedNative.locator("input.quic-datagram-fragment");
  const redundancy = persistedNative.locator("select.quic-datagram-redundancy");
  const datagramPadding = persistedNative.locator("input.quic-datagram-padding-toggle");
  const datagramFEC = persistedNative.locator("input.quic-datagram-fec-toggle");
  const datagramJitter = persistedNative.locator("input.quic-datagram-jitter");
  await expect(nativeDatagrams).not.toBeChecked();
  await expect(fragmentSize).toBeDisabled();
  await expect(fragmentSize).toHaveValue("0");
  await expect(redundancy).toBeDisabled();
  await expect(redundancy).toHaveValue("0");
  await expect(datagramPadding).not.toBeChecked();
  await expect(datagramPadding).toBeDisabled();
  await expect(datagramFEC).not.toBeChecked();
  await expect(datagramFEC).toBeDisabled();
  await expect(datagramJitter).toBeDisabled();
  await expect(datagramJitter).toHaveValue("0");
  await nativeDatagrams.check();
  await expect(datagramJitter).toBeEnabled();
  await expect(fragmentSize).toBeEnabled();
  await expect(redundancy).toBeDisabled();
  await expect(datagramPadding).toBeDisabled();
  await expect(datagramFEC).toBeDisabled();
  await datagramJitter.fill("501");
  await persistedNative.getByRole("button", { name: "Apply carrier" }).click();
  await expect(persistedNative.getByRole("alert")).toContainText("0 (off) or a whole number from 1–500 ms");
  await datagramJitter.fill("45");
  await fragmentSize.fill("64");
  await expect(redundancy).toBeEnabled();
  await expect(datagramPadding).toBeDisabled();
  await expect(datagramFEC).toBeEnabled();
  await expect(datagramFEC).not.toBeChecked();
  await redundancy.selectOption("1");
  await persistedNative.getByRole("button", { name: "Apply carrier" }).click();
  await expect(persistedNative.getByRole("alert")).toContainText("0 (off) or 128–1200 bytes");
  await fragmentSize.fill("512");
  await expect(redundancy).toHaveValue("1");
  await expect(datagramPadding).toBeEnabled();
  await expect(datagramPadding).not.toBeChecked();
  await expect(datagramFEC).toBeEnabled();
  await expect(datagramFEC).not.toBeChecked();
  // LC1P needs six bytes inside the configured wire target. A 512-byte target
  // can be selected, but lowering it to 133 clears the dependent padding
  // choice; restoring 512 does not silently re-enable it.
  await datagramPadding.check();
  await fragmentSize.fill("133");
  await expect(datagramPadding).not.toBeChecked();
  await expect(datagramPadding).toBeDisabled();
  // Single-erasure parity only needs a non-zero fragment limit, so lowering
  // the limit to 133 clears padding but leaves the parity toggle available.
  await expect(datagramFEC).toBeEnabled();
  await fragmentSize.fill("512");
  await expect(datagramPadding).toBeEnabled();
  await expect(datagramPadding).not.toBeChecked();
  await expect(datagramFEC).toBeEnabled();
  await datagramPadding.check();
  await datagramFEC.check();
  // Turning fragmentation off clears extra copies in the draft; selecting a
  // valid size again must not silently restore redundancy, padding or parity.
  await fragmentSize.fill("0");
  await expect(redundancy).toBeDisabled();
  await expect(redundancy).toHaveValue("0");
  await expect(datagramPadding).not.toBeChecked();
  await expect(datagramPadding).toBeDisabled();
  await expect(datagramFEC).not.toBeChecked();
  await expect(datagramFEC).toBeDisabled();
  await fragmentSize.fill("512");
  await expect(redundancy).toBeEnabled();
  await expect(redundancy).toHaveValue("0");
  await expect(datagramPadding).toBeEnabled();
  await expect(datagramPadding).not.toBeChecked();
  await expect(datagramFEC).toBeEnabled();
  await expect(datagramFEC).not.toBeChecked();
  await redundancy.selectOption("2");
  await datagramPadding.check();
  await datagramFEC.check();
  await persistedNative.getByRole("button", { name: "Apply carrier" }).click();
  await expect(persistedNative.getByRole("status")).toContainText("Enabling, disabling or changing the QUIC packet envelope closes old QUIC sessions");
  await expect(persistedNative.getByRole("alert")).toHaveCount(0);
  await page.reload();
  const persistedFragments = page.locator("form.transport-form");
  await expect(persistedFragments.locator("input.quic-datagram-toggle")).toBeChecked();
  await expect(persistedFragments.locator("input.quic-datagram-fragment")).toHaveValue("512");
  await expect(persistedFragments.locator("select.quic-datagram-redundancy")).toHaveValue("2");
  await expect(persistedFragments.locator("select.quic-datagram-redundancy")).toBeEnabled();
  await expect(persistedFragments.locator("input.quic-datagram-padding-toggle")).toBeChecked();
  await expect(persistedFragments.locator("input.quic-datagram-padding-toggle")).toBeEnabled();
  await expect(persistedFragments.locator("input.quic-datagram-fec-toggle")).toBeChecked();
  await expect(persistedFragments.locator("input.quic-datagram-fec-toggle")).toBeEnabled();
  await expect(persistedFragments.locator("input.quic-datagram-jitter")).toHaveValue("45");
  await expect(persistedFragments.locator("input.quic-datagram-jitter")).toBeEnabled();
  await expect(persistedFragments.locator(".transport-dirty")).toHaveCount(0);
  // A non-QUIC carrier clears all native-datagram options. Returning to QUIC
  // before saving must not restore padding or fragmentation from the draft.
  await transport.getByRole("radio", { name: /gRPC/ }).click();
  await transport.getByRole("radio", { name: /QUIC/ }).click();
  await expect(transport.locator("input.quic-datagram-toggle")).not.toBeChecked();
  await expect(transport.locator("input.quic-datagram-padding-toggle")).not.toBeChecked();
  await expect(transport.locator("input.quic-datagram-padding-toggle")).toBeDisabled();
  await expect(transport.locator("input.quic-datagram-fec-toggle")).not.toBeChecked();
  await expect(transport.locator("input.quic-datagram-fec-toggle")).toBeDisabled();
  await expect(transport.locator("input.quic-datagram-jitter")).toHaveValue("0");
  await expect(transport.locator("input.quic-datagram-jitter")).toBeDisabled();
  // Opt into both experimental hybrid handshakes through the real dashboard.
  // The outer policy is available only for the Go TLS stack; switching to a
  // browser persona clears only that outer draft option. The inner hybrid
  // handshake is independent of the outer stack and must survive the switch.
  await transport.getByRole("radio", { name: /gRPC/ }).click();
  await transport.locator("select.transport-select").selectOption("golang");
  const hybridPQ = transport.locator("input.tls-hybrid-pq-toggle");
  await expect(hybridPQ).toBeEnabled();
  await expect(hybridPQ).not.toBeChecked();
  await expect(transport.locator(".tls-hybrid-pq-option")).toContainText("Hybrid post-quantum outer key exchange");
  await expect(transport).toContainText("X25519MLKEM768 is the only key-exchange group and session tickets are disabled");
  await expect(transport).toContainText("Certificates and client authentication remain classical");
  await expect(transport).toContainText("The inner handshake is controlled separately");
  const innerHybridPQ = transport.locator("input.inner-hybrid-pq-toggle");
  await expect(innerHybridPQ).toBeEnabled();
  await expect(innerHybridPQ).not.toBeChecked();
  await expect(transport.locator(".inner-hybrid-pq-option")).toContainText("Hybrid post-quantum inner handshake");
  await expect(transport).toContainText("ephemeral X25519 + ML-KEM-768");
  await expect(transport).toContainText("No classical LC-1 fallback");
  await hybridPQ.check();
  await innerHybridPQ.check();
  await expect(hybridPQ).toBeChecked();
  await expect(innerHybridPQ).toBeChecked();
  await transport.getByRole("button", { name: "Apply carrier" }).click();
  await expect(transport.getByRole("status")).toContainText("Transport settings applied.");
  await expect(transport.getByRole("status")).toContainText("Switching the inner hybrid handshake affects only new inner handshakes");
  await expect(transport.getByRole("alert")).toHaveCount(0);
  await page.reload();
  const persistedHybrid = page.locator("form.transport-form");
  await expect(persistedHybrid.getByRole("radio", { name: /gRPC/ })).toHaveAttribute("aria-checked", "true");
  await expect(persistedHybrid.locator("select.transport-select")).toHaveValue("golang");
  await expect(persistedHybrid.locator("input.tls-hybrid-pq-toggle")).toBeChecked();
  await expect(persistedHybrid.locator("input.tls-hybrid-pq-toggle")).toBeEnabled();
  await expect(persistedHybrid.locator("input.inner-hybrid-pq-toggle")).toBeChecked();
  await expect(persistedHybrid.locator("input.inner-hybrid-pq-toggle")).toBeEnabled();
  await expect(persistedHybrid.locator(".transport-dirty")).toHaveCount(0);
  await persistedHybrid.locator("select.transport-select").selectOption("firefox");
  await expect(persistedHybrid.locator("input.tls-hybrid-pq-toggle")).not.toBeChecked();
  await expect(persistedHybrid.locator("input.tls-hybrid-pq-toggle")).toBeDisabled();
  await expect(persistedHybrid.locator("input.inner-hybrid-pq-toggle")).toBeChecked();
  await expect(persistedHybrid.locator("input.inner-hybrid-pq-toggle")).toBeEnabled();
  await expect(persistedHybrid.locator(".transport-dirty")).toBeVisible();
  await persistedHybrid.locator("select.transport-select").selectOption("golang");
  await expect(persistedHybrid.locator("input.tls-hybrid-pq-toggle")).toBeEnabled();
  await expect(persistedHybrid.locator("input.tls-hybrid-pq-toggle")).not.toBeChecked();
  await expect(persistedHybrid.locator("input.inner-hybrid-pq-toggle")).toBeChecked();
  await expect(persistedHybrid.locator("input.inner-hybrid-pq-toggle")).toBeEnabled();
  // Return to gRPC for the measured installed-client echo below.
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
  await expect(persisted.locator("input.tls-hybrid-pq-toggle")).not.toBeChecked();
  await expect(persisted.locator("input.tls-hybrid-pq-toggle")).toBeDisabled();
  await expect(persisted.locator("input.inner-hybrid-pq-toggle")).toBeChecked();
  await expect(persisted.locator("input.inner-hybrid-pq-toggle")).toBeEnabled();
  await expect(persisted.locator(".inner-hybrid-pq-option")).toContainText("Hybrid post-quantum inner handshake");
  await expect(persisted.locator('input[type="number"]').nth(0)).toHaveValue("3");
  await expect(persisted.locator('input[type="number"]').nth(1)).toHaveValue("500");

  // Traffic shaping profiles are now editable from the real dashboard. Start
  // from the persisted Legacy configuration above and prove the browser-only
  // controls are locked until Browser is selected.
  const shaped = persisted.locator("fieldset.shaping-fieldset");
  const shapingProfile = shaped.locator("select.shaping-profile-select");
  const shapingPadding = shaped.locator("input.shaping-padding");
  const shapingIdle = shaped.locator("input.shaping-idle-cover");
  const shapingJitter = shaped.locator("input.shaping-jitter");
  const shapingChaff = shaped.locator("input.shaping-chaff-burst");
  const shapingOpening = shaped.locator("input.shaping-opening-padding");
  await expect(shapingProfile).toHaveValue("legacy");
  await expect(shapingPadding).toHaveValue("3");
  await expect(shapingIdle).toHaveValue("500");
  await expect(shapingJitter).toBeDisabled();
  await expect(shapingJitter).toHaveValue("0");
  await expect(shapingChaff).toBeDisabled();
  await expect(shapingChaff).toHaveValue("0");
  await expect(shapingOpening).toBeDisabled();
  await expect(shapingOpening).toHaveValue("0");
  // Switching to Browser previews the same defaults the relay applies to
  // zero-valued fields. Explicit non-zero Legacy values for padding and idle
  // cover are kept; the three browser-only controls become editable.
  await shapingProfile.selectOption("browser");
  await expect(shapingJitter).toBeEnabled();
  await expect(shapingJitter).toHaveValue("4");
  await expect(shapingChaff).toBeEnabled();
  await expect(shapingChaff).toHaveValue("3");
  await expect(shapingOpening).toBeEnabled();
  await expect(shapingOpening).toHaveValue("3");
  await expect(shapingPadding).toHaveValue("3");
  await expect(shapingIdle).toHaveValue("500");
  // Browser cannot disable an individual shaping mechanism with zero: the
  // relay would replace zero with its default, so the dashboard explains the
  // allowed range instead of silently saving a different value.
  await shapingJitter.fill("0");
  await persisted.getByRole("button", { name: "Apply carrier" }).click();
  await expect(persisted.getByRole("alert")).toContainText("The Browser profile requires padding_blocks 1–64");
  await expect(persisted.getByRole("alert")).toContainText("Zero cannot disable an individual Browser parameter");
  await shapingJitter.fill("501");
  await persisted.getByRole("button", { name: "Apply carrier" }).click();
  await expect(persisted.getByRole("alert")).toContainText("Zero cannot disable an individual Browser parameter");
  await shapingOpening.fill("9");
  await shapingJitter.fill("17");
  await persisted.getByRole("button", { name: "Apply carrier" }).click();
  await expect(persisted.getByRole("alert")).toContainText("opening padding 1–8 frames");
  // Returning to Legacy clears browser-only values and disables their
  // controls. Zero padding and idle cover in Legacy are valid; choosing
  // Browser again previews the relay defaults of 12 blocks and 1800 ms.
  await shapingProfile.selectOption("legacy");
  await expect(shapingJitter).toBeDisabled();
  await expect(shapingJitter).toHaveValue("0");
  await expect(shapingChaff).toBeDisabled();
  await expect(shapingChaff).toHaveValue("0");
  await expect(shapingOpening).toBeDisabled();
  await expect(shapingOpening).toHaveValue("0");
  await shapingPadding.fill("0");
  await shapingIdle.fill("0");
  await shapingProfile.selectOption("browser");
  await expect(shapingPadding).toHaveValue("12");
  await expect(shapingIdle).toHaveValue("1800");
  await expect(shapingJitter).toHaveValue("4");
  await expect(shapingChaff).toHaveValue("3");
  await expect(shapingOpening).toHaveValue("3");
  await shapingPadding.fill("6");
  await shapingIdle.fill("2000");
  await shapingJitter.fill("17");
  await shapingChaff.fill("5");
  await shapingOpening.fill("2");
  await persisted.getByRole("button", { name: "Apply carrier" }).click();
  await expect(persisted.getByRole("status")).toContainText("Traffic shaping profile and parameter changes apply only to newly established sessions.");
  await expect(persisted.getByRole("alert")).toHaveCount(0);
  await page.reload();
  const persistedShaping = page.locator("form.transport-form");
  await expect(persistedShaping.getByRole("radio", { name: /gRPC/ })).toHaveAttribute("aria-checked", "true");
  await expect(persistedShaping.locator("select.shaping-profile-select")).toHaveValue("browser");
  await expect(persistedShaping.locator("input.shaping-padding")).toHaveValue("6");
  await expect(persistedShaping.locator("input.shaping-idle-cover")).toHaveValue("2000");
  await expect(persistedShaping.locator("input.shaping-jitter")).toBeEnabled();
  await expect(persistedShaping.locator("input.shaping-jitter")).toHaveValue("17");
  await expect(persistedShaping.locator("input.shaping-chaff-burst")).toBeEnabled();
  await expect(persistedShaping.locator("input.shaping-chaff-burst")).toHaveValue("5");
  await expect(persistedShaping.locator("input.shaping-opening-padding")).toBeEnabled();
  await expect(persistedShaping.locator("input.shaping-opening-padding")).toHaveValue("2");
  await expect(persistedShaping.locator(".transport-dirty")).toHaveCount(0);
  // Restore the Legacy profile used by the measured client echo below. Its
  // zero browser-only fields prove that switching profiles clears them.
  await persistedShaping.locator("select.shaping-profile-select").selectOption("legacy");
  const restoredShaping = persistedShaping.locator("fieldset.shaping-fieldset");
  await expect(restoredShaping.locator("input.shaping-jitter")).toBeDisabled();
  await expect(restoredShaping.locator("input.shaping-jitter")).toHaveValue("0");
  await expect(restoredShaping.locator("input.shaping-chaff-burst")).toBeDisabled();
  await expect(restoredShaping.locator("input.shaping-chaff-burst")).toHaveValue("0");
  await expect(restoredShaping.locator("input.shaping-opening-padding")).toBeDisabled();
  await expect(restoredShaping.locator("input.shaping-opening-padding")).toHaveValue("0");
  await restoredShaping.locator("input.shaping-padding").fill("3");
  await restoredShaping.locator("input.shaping-idle-cover").fill("500");
  await persistedShaping.getByRole("button", { name: "Apply carrier" }).click();
  await expect(persistedShaping.getByRole("status")).toContainText("Transport settings applied.");
  await expect(persistedShaping.getByRole("alert")).toHaveCount(0);
  await page.reload();
  const restored = page.locator("form.transport-form");
  await expect(restored.locator("select.shaping-profile-select")).toHaveValue("legacy");
  await expect(restored.locator("input.shaping-padding")).toHaveValue("3");
  await expect(restored.locator("input.shaping-idle-cover")).toHaveValue("500");
  await expect(restored.locator("input.shaping-jitter")).toBeDisabled();
  await expect(restored.locator("input.shaping-jitter")).toHaveValue("0");
  await expect(restored.locator("input.shaping-chaff-burst")).toBeDisabled();
  await expect(restored.locator("input.shaping-chaff-burst")).toHaveValue("0");
  await expect(restored.locator("input.shaping-opening-padding")).toBeDisabled();
  await expect(restored.locator("input.shaping-opening-padding")).toHaveValue("0");
  await expect(restored.locator(".transport-dirty")).toHaveCount(0);

  // Use a newly downloaded bundle and the installed lc binary to prove that
  // the advertised relay address really carries SOCKS5 traffic, then check
  // the exact backend accounting and the measurements rendered in Chromium.
  await page.getByRole("navigation", { name: "Primary" }).getByRole("button", { name: "Clients", exact: true }).click();
  await expect(page.getByRole("heading", { name: "Client identities" })).toBeVisible();
  const measuredLaptop = page.getByRole("row", { name: /E2E laptop/ });
  const measuredArchive = await downloadZip(page, measuredLaptop.getByRole("button", { name: /Download bundle/ }));
  const clientHome = mkdtempSync(join(tmpdir(), "lc-e2e-client-"));
  let child = null;
  let echo = null;
  const processLog = [];
  const readProcessLog = () => processLog.join("").slice(-6000);
  try {
    unpackClient(await measuredArchive.path(), clientHome);
    const configPath = join(clientHome, "client.json");
    const clientConfig = JSON.parse(readFileSync(configPath, "utf8"));
    const relayURL = new URL(clientConfig.server_url);
    expect(relayURL.protocol).toBe("https:");
    expect(relayURL.port).toBe(expectedProfile === "rootless" ? "8443" : "");
    expect(clientConfig.server_name).toBe(relayURL.hostname.replace(/^\[|\]$/g, ""));
    expect(clientConfig.transport.mode).toBe("grpc");
    expect(clientConfig.transport.lc_inner_hybrid_pq).toBe(true);
    const proxyPort = await freeLoopbackPort();
    clientConfig.listen = `127.0.0.1:${proxyPort}`;
    writeFileSync(configPath, `${JSON.stringify(clientConfig, null, 2)}\n`);

    child = spawn(lcBinary, ["client", "--config", configPath], { stdio: ["ignore", "pipe", "pipe"] });
    child.stdout.on("data", chunk => processLog.push(chunk.toString()));
    child.stderr.on("data", chunk => processLog.push(chunk.toString()));
    echo = await startEchoServer();
    await waitForProxy(proxyPort, child, readProcessLog);
    const payload = Buffer.alloc(32 * 1024 + 19);
    for (let index = 0; index < payload.length; index++) payload[index] = (index * 37 + 11) % 251;
    const transferStarted = Date.now();
    await socksEcho(proxyPort, echo.port, payload, readProcessLog);
    const pacedElapsedMs = Date.now() - transferStarted;
    // 16 KiB/s with a 16 KiB bucket: the 64 KiB full-duplex echo must take at
    // least three seconds once the initial bucket is spent. This measures the
    // installed client and relay, not a browser-side countdown.
    expect(pacedElapsedMs, "configured payload rate did not pace the real echo transfer").toBeGreaterThanOrEqual(2500);
    expect(child.exitCode, `installed lc client exited during traffic transfer: ${readProcessLog()}`).toBeNull();
    // A SOCKS connection ending does not end the multiplexed LC-1 carrier:
    // the installed client keeps it online for reuse. Stop the client before
    // inspecting archived counters so the server can drain the last session.
    await stopClient(child);

    let snapshot;
    await expect.poll(async () => {
      snapshot = await page.evaluate(async () => {
        const response = await fetch("/api/overview");
        if (!response.ok) throw new Error(`overview returned ${response.status}`);
        return response.json();
      });
      const row = (snapshot.transport_usage || []).find(item => item.mode === "grpc");
      // The client is stopped, so no admitted session should still be live.
      return Boolean(row && row.accepted === 1 && row.active === 0 &&
        row.payload_rx_bytes === payload.length && row.payload_tx_bytes === payload.length &&
        row.record_rx_bytes > payload.length && row.record_tx_bytes > payload.length);
    }, { timeout: 30_000, message: () => `relay did not archive accounting for the real installed-client echo: ${JSON.stringify(snapshot?.transport_usage)}` }).toBe(true);
    const measured = snapshot.transport_usage.find(item => item.mode === "grpc");
    expect(measured.record_rx_bytes - measured.payload_rx_bytes).toBe(measured.overhead_rx_bytes);
    expect(measured.record_tx_bytes - measured.payload_tx_bytes).toBe(measured.overhead_tx_bytes);
    expect(measured.overhead_rx_bytes).toBeGreaterThan(0);
    expect(measured.overhead_tx_bytes).toBeGreaterThan(0);
    expect(snapshot.traffic.payload_rx_bytes).toBe(payload.length);
    expect(snapshot.traffic.payload_tx_bytes).toBe(payload.length);
    expect(snapshot.traffic.overhead_rx_bytes).toBe(measured.overhead_rx_bytes);
    expect(snapshot.traffic.overhead_tx_bytes).toBe(measured.overhead_tx_bytes);

    // Refresh updates in place without reloading the browser session.
    await page.getByRole("navigation", { name: "Primary" }).getByRole("button", { name: "Overview", exact: true }).click();
    const ledger = page.locator("section.traffic-ledger");
    await expect(ledger).toBeVisible();
    await page.getByRole("button", { name: "Refresh", exact: true }).click();
    await expect(ledger).toBeVisible();
    const directions = ledger.locator(".ledger-direction");
    await expect(directions).toHaveCount(2);
    for (let index = 0; index < 2; index++) {
      await expect(directions.nth(index).locator(".ledger-primary strong")).toHaveText("32 KB");
      const breakdown = directions.nth(index).locator(".ledger-breakdown dd");
      await expect(breakdown.nth(0)).not.toHaveText("0 B");
      await expect(breakdown.nth(1)).not.toHaveText("0 B");
    }
    const activeTransport = page.locator(".transport-usage-row.active");
    await expect(activeTransport.locator(".transport-usage-name")).toHaveText("gRPC");
    const transportPayload = activeTransport.locator(".transport-usage-measure.is-payload b");
    await expect(transportPayload).toHaveCount(2);
    await expect(transportPayload.nth(0)).toContainText("32 KB");
    await expect(transportPayload.nth(1)).toContainText("32 KB");
    const transportOverhead = activeTransport.locator(".transport-usage-measure.is-overhead b");
    await expect(transportOverhead).toHaveCount(2);
    await expect(transportOverhead.nth(0)).not.toHaveText(/^[↓↑]0 B$/);
    await expect(transportOverhead.nth(1)).not.toHaveText(/^[↓↑]0 B$/);

    await page.getByRole("navigation", { name: "Primary" }).getByRole("button", { name: "Clients", exact: true }).click();
    await expect(page.getByRole("heading", { name: "Client identities" })).toBeVisible();
    const measuredRow = page.getByRole("row", { name: /E2E laptop/ });
    await expect(measuredRow.locator(".traffic-cell b")).toHaveText(["32 KB", "32 KB"]);
    const clientOverhead = measuredRow.locator(".traffic-overhead b");
    await expect(clientOverhead).toHaveCount(2);
    await expect(clientOverhead.nth(0)).not.toHaveText("0 B");
    await expect(clientOverhead.nth(1)).not.toHaveText("0 B");

    // The stopped client is offline and its quota counter has been flushed
    // durably. Only payload actually delivered in both directions is metered.
    await expect.poll(async () => page.evaluate(async () => {
      const response = await fetch("/api/clients");
      if (!response.ok) return `HTTP ${response.status}`;
      const { clients } = await response.json();
      const client = clients.find(item => item.name === "E2E laptop");
      return client ? `${client.online}:${client.traffic_used_bytes}:${client.traffic_quota_bytes}:${client.traffic_rate_bytes_per_sec}` : "missing";
    }), { timeout: 30_000, message: "durable quota and rate policy were not reported after the client stopped" }).toBe(`0:${payload.length * 2}:107374:16384`);
    await page.reload();
    await expect(page.getByRole("heading", { name: "Your relay, at a glance." })).toBeVisible();
    await page.getByRole("navigation", { name: "Primary" }).getByRole("button", { name: "Clients", exact: true }).click();
    await expect(page.getByRole("heading", { name: "Client identities" })).toBeVisible();
    await expect(measuredRow.locator(".quota-line")).toHaveClass("quota-line");
    await expect(measuredRow.locator(".quota-caption")).toContainText("64 KB / 104.9 KB");
    await expect(measuredRow.locator(".quota-meter")).toHaveAttribute("aria-valuenow", "61");
    await expect(measuredRow.locator(".quota-meter")).toHaveAttribute("aria-valuetext", "64 KB / 104.9 KB");

    // Lowering the budget below already-delivered traffic marks the identity
    // exhausted immediately, without touching lifetime transport telemetry.
    await measuredRow.getByRole("button", { name: "Access settings — E2E laptop" }).click();
    dialog = page.getByRole("dialog");
    await expect(dialog.getByRole("heading", { name: "Access limits" })).toBeVisible();
    expect(await dialog.getByLabel("Payload quota (GiB)", { exact: true }).inputValue()).toBe("0.0001");
    expect(await dialog.getByLabel("Payload rate cap (MiB/s)", { exact: true }).inputValue()).toBe("0.015625");
    expect(await dialog.locator(".access-quota-state").textContent()).toBe("40.8 KB remaining");
    expect(await dialog.getByRole("button", { name: "Reset usage", exact: true }).isEnabled()).toBe(true);
    await dialog.getByLabel("Payload quota (GiB)", { exact: true }).fill("0.000050");
    await dialog.getByLabel("Payload rate cap (MiB/s)", { exact: true }).fill("");
    await dialog.getByRole("button", { name: "Apply access limits", exact: true }).click();
    await expect(dialog).toHaveCount(0);
    await expect(measuredRow.locator(".quota-line")).toHaveClass("quota-line exhausted");
    await expect(measuredRow.locator(".quota-caption")).toContainText("64 KB / 52.4 KB");
    await expect(measuredRow.locator(".quota-meter")).toHaveAttribute("aria-valuenow", "100");
    await expect(measuredRow.locator(".quota-meter")).toHaveAttribute("aria-valuetext", "64 KB / 52.4 KB");
    await expect(measuredRow.locator(".rate-line")).toHaveCount(0);

    // Reload proves both the lower ceiling and exhausted state came back from
    // persistent state, not merely from the dialog's optimistic UI state.
    await page.reload();
    await expect(page.getByRole("heading", { name: "Your relay, at a glance." })).toBeVisible();
    await page.getByRole("navigation", { name: "Primary" }).getByRole("button", { name: "Clients", exact: true }).click();
    await expect(measuredRow.locator(".quota-line")).toHaveClass("quota-line exhausted");
    await measuredRow.getByRole("button", { name: "Access settings — E2E laptop" }).click();
    dialog = page.getByRole("dialog");
    await expect(dialog.getByLabel("Payload quota (GiB)", { exact: true })).toHaveValue("0.00005");
    expect(await dialog.locator(".access-quota-state").textContent()).toBe("11.6 KB over quota");
    await dialog.getByRole("button", { name: "Reset usage", exact: true }).click();
    await expect(dialog).toHaveCount(0);
    await expect(measuredRow.locator(".quota-line")).toHaveClass("quota-line");
    await expect(measuredRow.locator(".quota-caption")).toContainText("0 B / 52.4 KB");
    await expect(measuredRow.locator(".quota-meter")).toHaveAttribute("aria-valuenow", "0");
    await expect(measuredRow.locator(".quota-meter")).toHaveAttribute("aria-valuetext", "0 B / 52.4 KB");
    await expect(measuredRow.locator(".traffic-cell b")).toHaveText(["32 KB", "32 KB"]);
    await page.reload();
    await expect(page.getByRole("heading", { name: "Your relay, at a glance." })).toBeVisible();
    await page.getByRole("navigation", { name: "Primary" }).getByRole("button", { name: "Clients", exact: true }).click();
    await expect(measuredRow.locator(".quota-meter")).toHaveAttribute("aria-valuetext", "0 B / 52.4 KB");
    await expect(measuredRow.locator(".quota-line")).toHaveClass("quota-line");
    await expect(measuredRow.locator(".traffic-cell b")).toHaveText(["32 KB", "32 KB"]);
    await page.getByRole("navigation", { name: "Primary" }).getByRole("button", { name: "Overview", exact: true }).click();
    await expect(page.locator("section.traffic-ledger")).toBeVisible();
  } finally {
    if (child) await stopClient(child);
    if (echo) await echo.close();
    rmSync(clientHome, { recursive: true, force: true });
  }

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

  const notifySigning = notify.getByLabel("HMAC-SHA256 signing key", { exact: true });
  const signingKey = "e2e-hmac-key-0123456789abcdef0123456789";
  await expect(notifySigning).toHaveAttribute("type", "password");
  await expect(notifySigning).toHaveValue("");
  await expect(notifySigning).toHaveAttribute("placeholder", "Optional 32+ byte signing key");
  await expect(notify.locator(".notify-signature-state")).toHaveText("Unsigned (default)");
  await notifySigning.fill(signingKey);
  await notifySave.click();
  await expect(notify.getByRole("status")).toContainText("Notification settings saved.");
  await expect(notifySigning).toHaveValue("");
  await expect(notifySigning).toHaveAttribute("placeholder", "Signing key configured — leave blank to keep it");
  await expect(notify.locator(".notify-signature-state")).toHaveText("HMAC-SHA256 signing configured");
  await expect(notify.getByRole("button", { name: "Remove signing key", exact: true })).toBeVisible();
  await expect(notify).not.toContainText(signingKey);

  await page.reload();
  const persistedNotify = page.locator("section.notifications-card");
  await expect(persistedNotify.getByRole("heading", { name: "Lifecycle webhooks" })).toBeVisible();
  await expect(persistedNotify.locator(".soft-badge")).toHaveText("DELIVERY ENABLED");
  await expect(persistedNotify.locator(".notify-endpoint")).toHaveText("https://hooks.example.test/…");
  await expect(persistedNotify.getByLabel("Webhook URL", { exact: true })).toHaveValue("");
  await expect(persistedNotify.locator(".notify-signature-state")).toHaveText("HMAC-SHA256 signing configured");
  await expect(persistedNotify.getByLabel("HMAC-SHA256 signing key", { exact: true })).toHaveAttribute("placeholder", "Signing key configured — leave blank to keep it");
  await expect(persistedNotify).not.toContainText(webhookToken);
  await expect(persistedNotify).not.toContainText(signingKey);
  await persistedNotify.getByRole("switch", { name: "Enable webhook delivery" }).click();
  await expect(persistedNotify.getByRole("button", { name: "Send test event", exact: true })).toBeDisabled();
  await persistedNotify.getByRole("button", { name: "Save notification settings", exact: true }).click();
  await expect(persistedNotify.getByRole("status")).toContainText("Notification settings saved.");
  await expect(persistedNotify.locator(".soft-badge")).toHaveText("DELIVERY OFF");
  await expect(persistedNotify.locator(".notify-endpoint")).toHaveText("https://hooks.example.test/…");
  await persistedNotify.getByRole("button", { name: "Remove signing key", exact: true }).click();
  await expect(persistedNotify.getByRole("status")).toContainText("Signing key removed. Destination and delivery setting preserved.");
  await expect(persistedNotify.locator(".notify-signature-state")).toHaveText("Unsigned (default)");
  await expect(persistedNotify.getByRole("button", { name: "Remove signing key", exact: true })).toHaveCount(0);
  await expect(persistedNotify.locator(".notify-endpoint")).toHaveText("https://hooks.example.test/…");
  await persistedNotify.getByRole("button", { name: "Remove URL", exact: true }).click();
  await expect(persistedNotify.getByRole("status")).toContainText("Webhook destination and signing key removed; delivery disabled.");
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

  // Named operators have independent passwords and server-bound roles. The
  // primary administrator still manages them through the same panel.
  const primaryNav = page.getByRole("navigation", { name: "Primary" });
  await primaryNav.getByRole("button", { name: "Operators", exact: true }).click();
  await expect(page.getByRole("heading", { name: "Operators", exact: true })).toBeVisible();
  await expect(page.getByRole("heading", { name: "No named operators yet" })).toBeVisible();
  const viewerPassword = "E2E-Viewer-Read-Only-2026!";
  const adminPassword = "E2E-Named-Admin-2026!";
  await page.getByRole("button", { name: "New operator", exact: true }).click();
  dialog = page.getByRole("dialog");
  await expect(dialog.getByRole("heading", { name: "Create an operator" })).toBeVisible();
  await dialog.locator("#operator-name").fill("E2E Viewer");
  await dialog.locator("#operator-password").fill("short");
  await dialog.locator("#operator-confirm").fill("short");
  await dialog.getByRole("button", { name: "Create operator", exact: true }).click();
  await expect(dialog.getByRole("alert")).toHaveText("Use a password between 10 and 128 characters.");
  await dialog.locator("#operator-password").fill(viewerPassword);
  await dialog.locator("#operator-confirm").fill(viewerPassword);
  await dialog.locator("#operator-name").fill("root");
  await dialog.getByRole("button", { name: "Create operator", exact: true }).click();
  await expect(dialog.getByRole("alert")).toHaveText("That name is reserved for the built-in primary administrator.");
  await dialog.locator("#operator-name").fill("E2E Viewer");
  await dialog.getByRole("button", { name: "Create operator", exact: true }).click();
  await expect(dialog).toHaveCount(0);
  let viewerRow = page.getByRole("row", { name: /E2E Viewer/ });
  await expect(viewerRow.locator(".operator-role.viewer")).toHaveText("Viewer");
  await expect(viewerRow.locator(".status-cell")).toContainText("Active");
  await expect(page.locator(".operator-table")).not.toContainText(viewerPassword);

  // Editing the display name revokes old credentials; the password stays.
  await viewerRow.getByRole("button", { name: "Edit operator — E2E Viewer" }).click();
  dialog = page.getByRole("dialog");
  await expect(dialog.getByRole("heading", { name: "Edit operator" })).toBeVisible();
  await dialog.locator("#operator-name").fill("E2E Reader");
  await dialog.getByRole("button", { name: "Save changes", exact: true }).click();
  await expect(dialog).toHaveCount(0);
  let readerRow = page.getByRole("row", { name: /E2E Reader/ });
  await expect(readerRow.locator(".operator-role.viewer")).toHaveText("Viewer");
  await expect(page.getByRole("row", { name: /E2E Viewer/ })).toHaveCount(0);

  // A named administrator is a full operator but cannot disable or delete
  // the account carrying its own current session.
  await page.getByRole("button", { name: "New operator", exact: true }).click();
  dialog = page.getByRole("dialog");
  await dialog.locator("#operator-name").fill("E2E Admin");
  await dialog.locator("#operator-role").selectOption("admin");
  await dialog.locator("#operator-password").fill(adminPassword);
  await dialog.locator("#operator-confirm").fill(adminPassword);
  await dialog.getByRole("button", { name: "Create operator", exact: true }).click();
  await expect(dialog).toHaveCount(0);
  const namedAdminRow = page.getByRole("row", { name: /E2E Admin/ });
  await expect(namedAdminRow.locator(".operator-role.admin")).toHaveText("Administrator");
  await expect(page.locator(".operator-table")).not.toContainText(adminPassword);
  await namedAdminRow.getByRole("switch").click();
  await expect(namedAdminRow.getByRole("switch")).toHaveAttribute("aria-checked", "false");
  await expect(namedAdminRow.locator(".status-cell")).toContainText("Disabled");
  await namedAdminRow.getByRole("switch").click();
  await expect(namedAdminRow.getByRole("switch")).toHaveAttribute("aria-checked", "true");
  await page.reload();
  await expect(page.getByRole("heading", { name: "Your relay, at a glance." })).toBeVisible();
  await primaryNav.getByRole("button", { name: "Operators", exact: true }).click();
  readerRow = page.getByRole("row", { name: /E2E Reader/ });
  await expect(readerRow.locator(".operator-role.viewer")).toHaveText("Viewer");
  await expect(page.getByRole("row", { name: /E2E Admin/ }).locator(".operator-role.admin")).toHaveText("Administrator");

  // A renamed account's old login no longer exists. Login is case-insensitive
  // but displays the server's canonical name.
  await page.getByRole("button", { name: "Sign out" }).click();
  await expect(page.getByRole("heading", { name: "Welcome back." })).toBeVisible();
  await page.locator("#operator-username").fill("E2E Viewer");
  await page.locator("#admin-password").fill(viewerPassword);
  await page.getByRole("button", { name: "Unlock dashboard" }).click();
  await expect(page.getByRole("alert")).toHaveText("Unable to sign in right now.");
  await page.locator("#operator-username").fill("e2e reader");
  await page.locator("#admin-password").fill(viewerPassword);
  await page.getByRole("button", { name: "Unlock dashboard" }).click();
  await expect(page.getByRole("heading", { name: "Your relay, at a glance." })).toBeVisible();
  await expect(page.locator(".admin-chip strong")).toHaveText("Read-only operator");
  await expect(page.locator(".admin-chip small")).toHaveText("E2E Reader");
  await expect(page.locator(".viewer-scope strong")).toHaveText("Read-only access");
  await expect(page.locator(".endpoint-card")).toHaveCount(0);
  await expect(page.locator("form.transport-form")).toHaveCount(0);
  await expect(page.locator(".notifications-card")).toHaveCount(0);
  await expect(page.locator(".quick-card")).toHaveCount(0);
  await expect(primaryNav.getByRole("button", { name: "Operators", exact: true })).toHaveCount(0);
  await expect(primaryNav.getByRole("button", { name: "Audit trail", exact: true })).toHaveCount(0);
  await primaryNav.getByRole("button", { name: "Clients", exact: true }).click();
  await expect(page.getByRole("heading", { name: "Client identities" })).toBeVisible();
  const readOnlyLaptop = page.getByRole("row", { name: /E2E laptop/ });
  await expect(readOnlyLaptop).toBeVisible();
  await expect(readOnlyLaptop.locator(".read-only-label")).toHaveText("Read only");
  await expect(readOnlyLaptop.getByRole("switch")).toHaveCount(0);
  await expect(page.getByRole("button", { name: "New client", exact: true })).toHaveCount(0);

  // Hiding controls is not the security boundary: a viewer's live session is
  // allowed to read monitoring data but gets 403 for every sensitive action.
  const viewerAccess = await page.evaluate(async () => {
    const call = async (path, method = "GET", payload) => {
      const response = await fetch(path, {
        method, credentials: "same-origin", cache: "no-store",
        headers: { "X-LC-Request": "dashboard", ...(payload === undefined ? {} : { "Content-Type": "application/json" }) },
        ...(payload === undefined ? {} : { body: JSON.stringify(payload) })
      });
      return { status: response.status, text: await response.text() };
    };
    const overview = await call("/api/overview");
    const clients = await call("/api/clients");
    return {
      overview: JSON.parse(overview.text), clients: JSON.parse(clients.text),
      statuses: {
        overview: overview.status, clients: clients.status,
        notifications: (await call("/api/notifications")).status,
        operators: (await call("/api/operators")).status,
        audit: (await call("/api/audit")).status,
        authAudit: (await call("/api/auth-audit")).status,
        bundle: (await call("/api/clients/not-issued/bundle")).status,
        transport: (await call("/api/transport", "PUT", { transport: { mode: "grpc" } })).status,
        createClient: (await call("/api/clients", "POST", { name: "Viewer must not issue this" })).status,
        createOperator: (await call("/api/operators", "POST", { name: "Viewer must not create this", role: "viewer", password: "Viewer-forbidden-2026!" })).status
      }
    };
  });
  expect(viewerAccess.statuses).toEqual({
    overview: 200, clients: 200, notifications: 403, operators: 403, audit: 403, authAudit: 403, bundle: 403,
    transport: 403, createClient: 403, createOperator: 403
  });
  for (const field of ["host", "listen", "stream_path", "server_public_key", "certificate_fingerprint"]) {
    expect(viewerAccess.overview[field], `viewer overview.${field}`).toBe("");
  }
  expect(viewerAccess.overview.transport.mode).toBe("grpc");
  for (const field of ["path", "fingerprint", "lc_quic_packet_password"]) {
    expect(viewerAccess.overview.transport[field] ?? "", `viewer transport.${field}`).toBe("");
  }
  expect(viewerAccess.overview.product).toBe("lc");
  expect(viewerAccess.clients.clients).toHaveLength(1);
  expect(viewerAccess.clients.clients[0].name).toBe("E2E laptop");
  await expect(page.getByRole("heading", { name: "Client identities" })).toBeVisible();

  // A named administrator gets admin navigation and forms, with self-delete
  // and self-disable disabled in the UI as well.
  await page.getByRole("button", { name: "Sign out" }).click();
  await expect(page.getByRole("heading", { name: "Welcome back." })).toBeVisible();
  await page.locator("#operator-username").fill("e2e admin");
  await page.locator("#admin-password").fill(adminPassword);
  await page.getByRole("button", { name: "Unlock dashboard" }).click();
  await expect(page.getByRole("heading", { name: "Your relay, at a glance." })).toBeVisible();
  await expect(page.locator(".admin-chip strong")).toHaveText("Administrator");
  await expect(page.locator(".admin-chip small")).toHaveText("E2E Admin");
  await expect(page.locator(".endpoint-card")).toBeVisible();
  await expect(page.locator("form.transport-form")).toBeVisible();
  await primaryNav.getByRole("button", { name: "Operators", exact: true }).click();
  const selfRow = page.getByRole("row", { name: /E2E Admin/ });
  await expect(selfRow.getByRole("switch")).toBeDisabled();
  await expect(selfRow.getByRole("button", { name: "Delete operator — E2E Admin" })).toBeDisabled();
  await expect(selfRow.getByRole("button", { name: "Edit operator — E2E Admin" })).toBeEnabled();
  await expect(page.getByRole("row", { name: /E2E Reader/ })).toBeVisible();
  await primaryNav.getByRole("button", { name: "Audit trail", exact: true }).click();
  await expect(page.getByRole("heading", { name: "Audit trail", exact: true })).toBeVisible();
  await expect(page.locator(".audit-table tbody tr").first()).toBeVisible();
  await expect(page.locator('[data-auth-audit-section="sign-ins"]')).toBeVisible();
  await expect(page.locator(".auth-audit-table tbody tr").first()).toBeVisible();
  await expect(page.locator(".audit-page")).not.toContainText(viewerPassword);
  await expect(page.locator(".audit-page")).not.toContainText(adminPassword);

  // Signing out a named administrator does not affect the primary account.
  await page.getByRole("button", { name: "Sign out" }).click();
  await expect(page.getByRole("heading", { name: "Welcome back." })).toBeVisible();
  await page.locator("#operator-username").fill("");
  await page.locator("#admin-password").fill(password);
  await page.getByRole("button", { name: "Unlock dashboard" }).click();
  await expect(page.getByRole("heading", { name: "Your relay, at a glance." })).toBeVisible();
  await expect(page.locator(".admin-chip small")).toHaveText("root@lc-relay");

  // The primary administrator can read the same bounded mutation record as
  // the API, newest first. The viewer's forbidden mutations are absent, while
  // sign-in outcomes appear only in their separate ring below it.
  await primaryNav.getByRole("button", { name: "Audit trail", exact: true }).click();
  const auditPage = page.locator(".audit-page");
  await expect(page.getByRole("heading", { name: "Audit trail", exact: true })).toBeVisible();
  await expect(auditPage.locator(".audit-guide")).toBeVisible();
  await expect(auditPage.locator(".audit-summary")).toBeVisible();
  await expect(auditPage.getByRole("alert")).toHaveCount(0);
  const auditResponse = await page.evaluate(async () => {
    const response = await fetch("/api/audit", { credentials: "same-origin", cache: "no-store", headers: { "X-LC-Request": "dashboard" } });
    return { status: response.status, body: await response.json() };
  });
  expect(auditResponse.status).toBe(200);
  const trail = auditResponse.body;
  expect(trail.capacity).toBe(256);
  expect(trail.events.length).toBeGreaterThan(0);
  expect(trail.events.length).toBeLessThanOrEqual(trail.capacity);
  expect(trail.total_recorded).toBeGreaterThanOrEqual(trail.events.length);
  for (let i = 1; i < trail.events.length; i++) {
    expect(trail.events[i - 1].sequence).toBeGreaterThan(trail.events[i].sequence);
  }
  for (const event of trail.events) {
    expect(event.actor).toBe("Primary administrator");
    expect(event.role).toBe("admin");
    // Creation routes answer 201; the trail preserves the original 2xx status.
    expect(event.status).toBeGreaterThanOrEqual(200);
    expect(event.status).toBeLessThan(300);
    expect(event.operator).toBeUndefined();
    expect(Object.keys(event).sort()).toEqual(["action", "actor", "method", "path", "role", "sequence", "status", "timestamp"]);
  }
  const actions = trail.events.map(event => event.action);
  for (const action of ["client.create", "transport.update", "operator.create", "operator.update"]) {
    expect(actions, `audited ${action}`).toContain(action);
  }
  expect(actions).not.toContain("operator.delete");
  const nf = new Intl.NumberFormat("en-US");
  const auditRows = auditPage.locator(".audit-table tbody tr");
  await expect(auditPage.locator('[data-audit-stat="total"] strong')).toHaveText(nf.format(trail.total_recorded));
  await expect(auditPage.locator('[data-audit-stat="retained"] strong')).toHaveText(nf.format(trail.events.length));
  await expect(auditPage.locator('[data-audit-stat="capacity"] strong')).toHaveText("256");
  await expect(auditRows).toHaveCount(trail.events.length);
  const newest = trail.events[0];
  const newestRow = auditRows.first();
  await expect(newestRow).toHaveAttribute("data-audit-sequence", String(newest.sequence));
  await expect(newestRow.locator(".audit-sequence")).toHaveText(`#${nf.format(newest.sequence)}`);
  await expect(newestRow.locator(".audit-time")).toHaveAttribute("datetime", newest.timestamp);
  await expect(newestRow.locator(".audit-time")).not.toHaveText("—");
  await expect(newestRow.locator(".audit-actor strong")).toHaveText("Primary administrator");
  await expect(newestRow.locator(".audit-actor .identity-text span")).toHaveText("Built-in account");
  await expect(newestRow.locator(".operator-role.admin")).toHaveText("Administrator");
  expect(newest.action).toBe("operator.update");
  expect(newest.method).toBe("PATCH");
  await expect(newestRow.locator(".audit-action strong")).toHaveText("Update operator");
  await expect(newestRow.locator(".audit-method")).toHaveAttribute("data-method", newest.method);
  await expect(newestRow.locator(".audit-method")).toHaveText(newest.method);
  await expect(newestRow.locator(".audit-status")).toHaveText(String(newest.status));
  await expect(newestRow.locator(".audit-action code")).toHaveText(newest.action);
  await expect(newestRow.locator(".audit-path")).toHaveText(newest.path);
  const readOnlyControls = auditPage.locator("button, input, select, textarea, a[href]");
  await expect(readOnlyControls).toHaveCount(1);
  await expect(readOnlyControls.first()).toHaveAttribute("aria-label", "Refresh");
  await expect(auditPage).not.toContainText(webhookToken);
  await expect(auditPage).not.toContainText(viewerPassword);
  await expect(auditPage).not.toContainText(adminPassword);

  // Sign-in outcomes are a separate read-only projection. Failed attempts
  // (including a renamed account's old name) and successful built-in, viewer
  // and named-admin sign-ins are visible without ever exposing a password.
  const authSection = auditPage.locator('[data-auth-audit-section="sign-ins"]');
  await expect(authSection).toBeVisible();
  await expect(authSection.getByRole("heading", { name: "Administrator sign-in outcomes", exact: true })).toBeVisible();
  await expect(authSection.locator("button, input, select, textarea, a[href]")).toHaveCount(0);
  const authResponse = await page.evaluate(async () => {
    const response = await fetch("/api/auth-audit", { credentials: "same-origin", cache: "no-store", headers: { "X-LC-Request": "dashboard" } });
    return { status: response.status, body: await response.json() };
  });
  expect(authResponse.status).toBe(200);
  const signInTrail = authResponse.body;
  expect(signInTrail.capacity).toBe(128);
  expect(signInTrail.events.length).toBeGreaterThan(0);
  expect(signInTrail.events.length).toBeLessThanOrEqual(signInTrail.capacity);
  expect(signInTrail.total_recorded).toBeGreaterThanOrEqual(signInTrail.events.length);
  for (let i = 1; i < signInTrail.events.length; i++) {
    expect(signInTrail.events[i - 1].sequence).toBeGreaterThan(signInTrail.events[i].sequence);
  }
  for (const event of signInTrail.events) {
    expect(["success", "failure"]).toContain(event.outcome);
    expect(event.method).toBe("POST");
    expect(event.path).toBe("/api/auth/login");
    expect(typeof event.name).toBe("string");
    expect(event.name.length).toBeGreaterThan(0);
    expect(event.name).not.toMatch(/[\u0000-\u001f\u007f]/);
    if (event.outcome === "failure") {
      expect(event.status).toBe(401);
      expect(event.operator).toBeUndefined();
      expect(event.role).toBeUndefined();
    } else {
      expect(event.status).toBe(200);
      expect(["admin", "viewer"]).toContain(event.role);
    }
  }
  const failedPrimary = signInTrail.events.find(event => event.outcome === "failure" && event.name === "Primary administrator");
  expect(failedPrimary).toBeDefined();
  const renamedViewerFailure = signInTrail.events.find(event => event.outcome === "failure" && event.name === "E2E Viewer");
  expect(renamedViewerFailure).toBeDefined();
  const viewerSuccess = signInTrail.events.find(event => event.outcome === "success" && event.name === "E2E Reader");
  expect(viewerSuccess).toBeDefined();
  expect(viewerSuccess.role).toBe("viewer");
  expect(typeof viewerSuccess.operator).toBe("string");
  const namedAdminSuccess = signInTrail.events.find(event => event.outcome === "success" && event.name === "E2E Admin");
  expect(namedAdminSuccess).toBeDefined();
  expect(namedAdminSuccess.role).toBe("admin");
  expect(typeof namedAdminSuccess.operator).toBe("string");
  const primarySuccess = signInTrail.events.find(event => event.outcome === "success" && event.name === "Primary administrator");
  expect(primarySuccess).toBeDefined();
  expect(primarySuccess.role).toBe("admin");
  expect(primarySuccess.operator).toBeUndefined();
  expect(signInTrail.events[0]).toEqual(primarySuccess);
  const serializedSignIns = JSON.stringify(signInTrail);
  for (const secret of [password, "definitely-the-wrong-password", viewerPassword, adminPassword]) {
    expect(serializedSignIns).not.toContain(secret);
  }
  await expect(authSection.locator('[data-auth-audit-stat="total"] strong')).toHaveText(nf.format(signInTrail.total_recorded));
  await expect(authSection.locator('[data-auth-audit-stat="retained"] strong')).toHaveText(nf.format(signInTrail.events.length));
  await expect(authSection.locator('[data-auth-audit-stat="capacity"] strong')).toHaveText("128");
  const signInRows = authSection.locator(".auth-audit-table tbody tr");
  await expect(signInRows).toHaveCount(signInTrail.events.length);
  const newestSignInRow = signInRows.first();
  await expect(newestSignInRow).toHaveAttribute("data-auth-audit-sequence", String(primarySuccess.sequence));
  await expect(newestSignInRow).toHaveAttribute("data-auth-audit-outcome", "success");
  await expect(newestSignInRow.locator(".audit-sequence")).toHaveText(`#${nf.format(primarySuccess.sequence)}`);
  await expect(newestSignInRow.locator(".audit-time")).toHaveAttribute("datetime", primarySuccess.timestamp);
  await expect(newestSignInRow.locator(".audit-time")).not.toHaveText("—");
  await expect(newestSignInRow.locator(".auth-audit-outcome")).toHaveText("Succeeded");
  await expect(newestSignInRow.locator(".auth-audit-outcome")).toHaveClass(/success/);
  await expect(newestSignInRow.locator(".auth-audit-account-text strong")).toHaveText("Primary administrator");
  await expect(newestSignInRow.locator(".auth-audit-role.admin")).toHaveText("Administrator");
  await expect(newestSignInRow.locator(".audit-method")).toHaveText("POST");
  await expect(newestSignInRow.locator(".audit-status")).toHaveText("200");
  await expect(newestSignInRow.locator(".audit-path")).toHaveText("/api/auth/login");
  const viewerFailureRow = authSection.locator('.auth-audit-table tr[data-auth-audit-outcome="failure"]', { hasText: "E2E Viewer" });
  await expect(viewerFailureRow).toHaveCount(1);
  await expect(viewerFailureRow.locator(".auth-audit-outcome")).toHaveText("Failed");
  await expect(viewerFailureRow.locator(".auth-audit-outcome")).toHaveClass(/failure/);
  await expect(viewerFailureRow.locator(".auth-audit-role.none")).toHaveText("—");
  await expect(viewerFailureRow.locator(".audit-status")).toHaveText("401");
  await expect(viewerFailureRow.locator(".audit-status")).toHaveAttribute("data-outcome", "failure");
  const viewerSuccessRow = authSection.locator(".auth-audit-table tbody tr", { hasText: "E2E Reader" });
  await expect(viewerSuccessRow).toHaveCount(1);
  await expect(viewerSuccessRow.locator(".auth-audit-outcome")).toHaveText("Succeeded");
  await expect(viewerSuccessRow.locator(".auth-audit-role.viewer")).toHaveText("Viewer");
  const shortOperator = id => id.length > 16 ? `${id.slice(0, 8)}…${id.slice(-4)}` : id;
  await expect(viewerSuccessRow.locator(".auth-audit-account-text span")).toHaveText(shortOperator(viewerSuccess.operator));
  await expect(authSection).not.toContainText(password);
  await expect(authSection).not.toContainText("definitely-the-wrong-password");
  await expect(authSection).not.toContainText(viewerPassword);
  await expect(authSection).not.toContainText(adminPassword);

  expect(jsErrors, `uncaught browser errors: ${jsErrors.join(" | ")}`).toEqual([]);
  expect(serverErrors, `unexpected 5xx responses: ${serverErrors.join(" | ")}`).toEqual([]);
});
