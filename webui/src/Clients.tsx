import { useCallback, useEffect, useMemo, useState, type FormEvent, type ReactNode } from "react";
import type { Client, ClientUpdate, CreatedClient, Locale } from "./types";
import type { T } from "./Dashboard";
import { ApiError, api } from "./api";
import { formatBytes, formatClock, formatDate, formatDateTime, formatNumber, shortId } from "./format";
import {
  IconCheck, IconCopy, IconDownload, IconKey, IconPlus, IconRefresh, IconSearch, IconTrash,
  IconTune, IconUpload, IconX
} from "./icons";

interface Props {
  locale: Locale;
  t: T;
  readOnly?: boolean;
  onUnauthorized: () => void;
}

type DialogState =
  | { kind: "create" }
  | { kind: "secret"; data: CreatedClient; rotated: boolean }
  | { kind: "access"; client: Client }
  | { kind: "rotate"; client: Client }
  | { kind: "delete"; client: Client }
  | null;

type Filter = "all" | "enabled" | "paused";

function fileNameFor(id: string): string {
  return `lc-${id.slice(0, 12)}.zip`;
}

const MAX_SESSION_LIMIT = 64;
const BYTES_PER_GIB = 1073741824;
const BYTES_PER_MIB = 1048576n;
const MAX_RATE_BYTES_PER_SEC = 1099511627776n;

function parseQuotaGiB(raw: string): number | null {
  const text = raw.trim();
  if (text === "") return 0;
  const match = /^(\d{1,7})(?:\.(\d{1,6}))?$/.exec(text);
  if (!match) return null;
  // Integer arithmetic avoids floating-point rounding at a configured ceiling.
  const scaled = BigInt(match[1]) * 1000000n + BigInt((match[2] ?? "").padEnd(6, "0"));
  const bytes = (scaled * 1073741824n + 500000n) / 1000000n;
  return bytes <= 1125899906842624n ? Number(bytes) : null;
}

function quotaInputFromBytes(bytes: number): string {
  if (!(bytes > 0)) return "";
  let whole = Math.floor(bytes / BYTES_PER_GIB);
  let fraction = Math.round((bytes - whole * BYTES_PER_GIB) * 1000000 / BYTES_PER_GIB);
  if (fraction >= 1000000) { whole += 1; fraction -= 1000000; }
  if (fraction === 0) return whole === 0 ? "0.000001" : String(whole);
  return `${whole}.${String(fraction).padStart(6, "0").replace(/0+$/, "")}`;
}

function parseRateMiB(raw: string): number | null {
  const text = raw.trim();
  if (text === "") return 0;
  const match = /^(\d{1,7})(?:\.(\d{1,6}))?$/.exec(text);
  if (!match) return null;
  // The API stores exact bytes/s. Round only once, at the final byte, and
  // keep the arithmetic in BigInt: one TiB/s is beyond safe float products.
  const scaled = BigInt(match[1]) * 1000000n + BigInt((match[2] ?? "").padEnd(6, "0"));
  const bytes = (scaled * BYTES_PER_MIB + 500000n) / 1000000n;
  return bytes <= MAX_RATE_BYTES_PER_SEC ? Number(bytes) : null;
}

function rateInputFromBytes(bytes: number): string {
  if (!(bytes > 0)) return "";
  const unit = Number(BYTES_PER_MIB);
  let whole = Math.floor(bytes / unit);
  let fraction = Math.round((bytes - whole * unit) * 1000000 / unit);
  if (fraction >= 1000000) { whole += 1; fraction -= 1000000; }
  if (fraction === 0) return whole === 0 ? "0.000001" : String(whole);
  return `${whole}.${String(fraction).padStart(6, "0").replace(/0+$/, "")}`;
}

function pad2(value: number): string {
  return String(value).padStart(2, "0");
}

function toDateTimeInput(value?: string): string {
  if (!value) return "";
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return "";
  return `${date.getFullYear()}-${pad2(date.getMonth() + 1)}-${pad2(date.getDate())}T${pad2(date.getHours())}:${pad2(date.getMinutes())}`;
}

function parseSessionLimit(raw: string): number | null {
  const text = raw.trim();
  if (text === "") return 0;
  if (!/^\d+$/.test(text)) return null;
  const value = Number(text);
  return Number.isSafeInteger(value) && value >= 0 && value <= MAX_SESSION_LIMIT ? value : null;
}

function saveBlob(blob: Blob, filename: string) {
  const url = URL.createObjectURL(blob);
  const anchor = document.createElement("a");
  anchor.href = url;
  anchor.download = filename;
  document.body.appendChild(anchor);
  anchor.click();
  anchor.remove();
  window.setTimeout(() => URL.revokeObjectURL(url), 2000);
}

async function copyValue(text: string) {
  if (navigator.clipboard?.writeText) { await navigator.clipboard.writeText(text); return; }
  const area = document.createElement("textarea");
  area.value = text;
  area.style.position = "fixed";
  area.style.opacity = "0";
  document.body.appendChild(area);
  area.select();
  document.execCommand("copy");
  area.remove();
}

export function ClientsPage({ locale, t, readOnly = false, onUnauthorized }: Props) {
  const [clients, setClients] = useState<Client[] | null>(null);
  const [loadError, setLoadError] = useState("");
  const [actionError, setActionError] = useState("");
  const [query, setQuery] = useState("");
  const [filter, setFilter] = useState<Filter>("all");
  const [dialog, setDialog] = useState<DialogState>(null);
  const [busyId, setBusyId] = useState<string | null>(null);
  const [spinning, setSpinning] = useState(false);

  const load = useCallback(async (manual = false) => {
    if (manual) setSpinning(true);
    try {
      const next = await api.clients();
      setClients(next);
      setLoadError("");
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) { onUnauthorized(); return; }
      if (!manual) setLoadError(err instanceof TypeError ? t("networkError") : t("errorGeneric"));
    } finally {
      if (manual) setSpinning(false);
    }
  }, [onUnauthorized, t]);

  useEffect(() => {
    void load();
    const timer = window.setInterval(() => { if (!document.hidden) void load(); }, 10000);
    return () => window.clearInterval(timer);
  }, [load]);

  const counts = useMemo(() => {
    const all = clients ?? [];
    return { all: all.length, enabled: all.filter(c => c.enabled).length, paused: all.filter(c => !c.enabled).length };
  }, [clients]);

  const visible = useMemo(() => {
    const q = query.trim().toLowerCase();
    return (clients ?? []).filter(c => {
      if (filter === "enabled" && !c.enabled) return false;
      if (filter === "paused" && c.enabled) return false;
      if (!q) return true;
      return c.name.toLowerCase().includes(q) || c.id.toLowerCase().includes(q);
    });
  }, [clients, filter, query]);

  function report(err: unknown, fallback: string) {
    if (err instanceof ApiError && err.status === 401) { onUnauthorized(); return; }
    setActionError(fallback);
  }

  async function toggle(c: Client) {
    setBusyId(c.id); setActionError("");
    try {
      const updated = await api.updateClient(c.id, { enabled: !c.enabled });
      setClients(prev => prev ? prev.map(item => item.id === updated.id ? updated : item) : prev);
    } catch (err) { report(err, t("toggleFailed")); }
    finally { setBusyId(null); }
  }

  async function download(c: Client) {
    setBusyId(c.id); setActionError("");
    try { saveBlob(await api.bundle(c.id), fileNameFor(c.id)); }
    catch (err) { report(err, t("bundleFailed")); }
    finally { setBusyId(null); }
  }

  async function confirmRotate(client: Client) {
    setBusyId(client.id); setActionError("");
    try {
      const data = await api.rotateClient(client.id);
      setClients(prev => prev ? prev.map(item => item.id === client.id ? data.client : item) : prev);
      setDialog({ kind: "secret", data, rotated: true });
    } catch (err) { setDialog(null); report(err, t("rotateFailed")); }
    finally { setBusyId(null); }
  }

  async function confirmDelete(client: Client) {
    setBusyId(client.id); setActionError("");
    try {
      await api.deleteClient(client.id);
      setClients(prev => prev ? prev.filter(item => item.id !== client.id) : prev);
      setDialog(null);
    } catch (err) { setDialog(null); report(err, t("deleteFailed")); }
    finally { setBusyId(null); }
  }

  function onCreated(data: CreatedClient) {
    setClients(prev => prev ? [data.client, ...prev] : [data.client]);
    setDialog({ kind: "secret", data, rotated: false });
  }

  const tabs: { id: Filter; label: string; count: number }[] = [
    { id: "all", label: t("allClients"), count: counts.all },
    { id: "enabled", label: t("activeClients"), count: counts.enabled },
    { id: "paused", label: t("pausedClients"), count: counts.paused }
  ];

  return (
    <div className="page-enter">
      <section className="page-head">
        <div>
          <div className="eyebrow"><span className="pulse-dot" />{t("clientsEyebrow")}</div>
          <h1>{t("clientsTitle")}</h1>
          <p>{t("clientsDesc")}</p>
        </div>
        <div className="head-actions">
          <button type="button" className="btn ghost icon-only" onClick={() => void load(true)} aria-label={t("refresh")} title={t("refresh")}><IconRefresh size={18} className={spinning ? "spin" : ""} /></button>
          {!readOnly && <button type="button" className="btn primary" onClick={() => { setActionError(""); setDialog({ kind: "create" }); }}><IconPlus size={17} />{t("newClient")}</button>}
        </div>
      </section>
      {actionError && <div className="inline-error" role="alert">{actionError}<button type="button" onClick={() => setActionError("")} aria-label={t("cancel")}><IconX size={15} /></button></div>}
      <section className="list-toolbar">
        <div className="search-box"><IconSearch size={17} /><input value={query} onChange={e => setQuery(e.target.value)} placeholder={t("searchPlaceholder")} aria-label={t("searchPlaceholder")} /></div>
        <div className="filter-tabs" role="tablist" aria-label="Filter clients">
          {tabs.map(tab => <button key={tab.id} type="button" role="tab" aria-selected={filter === tab.id} className={filter === tab.id ? "filter-tab active" : "filter-tab"} onClick={() => setFilter(tab.id)}>{tab.label}<span>{formatNumber(tab.count, locale)}</span></button>)}
        </div>
      </section>
      {loadError && <div className="inline-error" role="alert">{loadError}</div>}
      {!clients && !loadError && <div className="client-skeleton">{[0, 1, 2].map(i => <div key={i} className="skeleton-row"><span /><span /><span /></div>)}</div>}
      {clients && clients.length === 0 && (
        <div className="empty-state"><div className="empty-art"><div className="empty-ring" /><IconKey size={36} /></div><h3>{t("emptyTitle")}</h3><p>{t("emptyDesc")}</p>{!readOnly && <button type="button" className="btn primary" onClick={() => setDialog({ kind: "create" })}><IconPlus size={17} />{t("createFirst")}</button>}</div>
      )}
      {clients && clients.length > 0 && visible.length === 0 && (
        <div className="empty-state compact"><h3>{t("emptyFilterTitle")}</h3><p>{t("emptyFilterDesc")}</p><button type="button" className="btn ghost" onClick={() => { setQuery(""); setFilter("all"); }}>{t("clearFilters")}</button></div>
      )}
      {visible.length > 0 && (
        <div className="table-card">
          <table className="client-table">
            <thead><tr><th>{t("colIdentity")}</th><th>{t("colStatus")}</th><th>{t("colTraffic")}</th><th>{t("colEnrolled")}</th><th className="align-right">{t("colActions")}</th></tr></thead>
            <tbody>
              {visible.map(c => {
                const paused = !c.enabled;
                const expired = c.enabled && c.expired;
                const online = c.enabled && c.online > 0;
                const statusClass = paused ? "paused" : expired ? "expired" : online ? "online" : "offline";
                const statusLabel = t(paused ? "statusPaused" : expired ? "statusExpired" : online ? "statusOnline" : "statusOffline");
                const rowBusy = busyId === c.id;
                const limitLabel = c.max_devices === 0 ? t("accessUnlimited") : c.max_devices === 1 ? t("accessOneSession") : t("accessSessionCount", { count: formatNumber(c.max_devices, locale) });
                const expiryLabel = c.expires_at ? t(c.expired ? "accessExpiredAt" : "accessUntil", { time: formatDateTime(c.expires_at, locale) }) : t("accessNoExpiry");
                const quota = c.traffic_quota_bytes ?? 0;
                const quotaUsed = c.traffic_used_bytes ?? 0;
                const quotaExhausted = c.traffic_quota_exhausted || (quota > 0 && quotaUsed >= quota);
                const quotaPercent = quota > 0 ? Math.min(100, quotaUsed / quota * 100) : 0;
                const rateCap = c.traffic_rate_bytes_per_sec ?? 0;
                return (
                  <tr key={c.id} className={paused ? "row-paused" : expired ? "row-expired" : ""}>
                    <td data-label={t("colIdentity")}>
                      <div className="identity-cell"><div className={paused ? "client-avatar paused" : "client-avatar"}>{c.name.trim().slice(0, 1).toUpperCase() || "?"}</div><div className="identity-text"><strong>{c.name}</strong><span title={c.id}>{shortId(c.id)}</span></div></div>
                    </td>
                    <td data-label={t("colStatus")}>
                      <div className="status-stack">
                        <div className="status-cell"><span className={`status-dot ${statusClass}`} /><span>{statusLabel}</span>{c.online > 1 && !expired && <span className="session-count">×{c.online}</span>}</div>
                        <div className="access-brief">
                          <span className={c.max_devices === 0 ? "limit-badge unlimited" : "limit-badge"}>{limitLabel}</span>
                          <span className={c.expired ? "expiry-note expired" : "expiry-note"}>{expiryLabel}</span>
                        </div>
                      </div>
                    </td>
                    <td data-label={t("colTraffic")}>
                      <div className="traffic-stack">
                        <div className="traffic-cell" title={t("clientPayloadHint")}>
                          <span className="traffic-kind">{t("clientPayloadLabel")}</span>
                          <span title={t("trafficToClients")} aria-label={`${t("trafficToClients")} ${formatBytes(c.payload_tx_bytes ?? 0, locale)}`}><IconDownload size={14} /><b>{formatBytes(c.payload_tx_bytes ?? 0, locale)}</b></span>
                          <span title={t("trafficFromClients")} aria-label={`${t("trafficFromClients")} ${formatBytes(c.payload_rx_bytes ?? 0, locale)}`}><IconUpload size={14} /><b>{formatBytes(c.payload_rx_bytes ?? 0, locale)}</b></span>
                        </div>
                        <div className="traffic-overhead" title={t("clientOverheadHint")}>
                          <span className="traffic-kind">{t("clientOverheadLabel")}</span>
                          <span aria-label={`${t("trafficToClients")} ${formatBytes(c.overhead_tx_bytes ?? 0, locale)}`}><IconDownload size={11} /><b>{formatBytes(c.overhead_tx_bytes ?? 0, locale)}</b></span>
                          <span aria-label={`${t("trafficFromClients")} ${formatBytes(c.overhead_rx_bytes ?? 0, locale)}`}><IconUpload size={11} /><b>{formatBytes(c.overhead_rx_bytes ?? 0, locale)}</b></span>
                        </div>
                        {quota > 0 && <div className={quotaExhausted ? "quota-line exhausted" : "quota-line"} title={t("accessQuotaHint")}>
                          <div className="quota-caption"><span>{t("clientQuotaLabel")}</span><b>{formatBytes(quotaUsed, locale)} / {formatBytes(quota, locale)}</b></div>
                          <div className="quota-meter" role="progressbar" aria-label={`${t("accessQuotaMeter")} — ${c.name}`} aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.round(quotaPercent)} aria-valuetext={`${formatBytes(quotaUsed, locale)} / ${formatBytes(quota, locale)}`}><span style={{ width: `${quotaPercent}%` }} /></div>
                        </div>}
                        {rateCap > 0 && <div className="rate-line" title={t("clientRateHint")} aria-label={`${t("clientRateLabel")} ${formatBytes(rateCap, locale)}/s`}>
                          <span className="rate-dot" /><span>{t("clientRateLabel")}</span><b>{formatBytes(rateCap, locale)}/s</b>
                        </div>}
                      </div>
                      <div className="traffic-when">{c.last_seen ? t("lastSeen", { time: formatClock(c.last_seen, locale) }) : t("neverConnected")}</div>
                    </td>
                    <td data-label={t("colEnrolled")}><span className="date-cell">{formatDate(c.created_at, locale)}</span></td>
                    <td data-label={t("colActions")}>
                      {readOnly ? <div className="row-actions"><span className="read-only-label">{t("viewerReadOnly")}</span></div> : <div className="row-actions">
                        <button type="button" role="switch" aria-checked={c.enabled} aria-label={t(c.enabled ? "toggleDisable" : "toggleEnable")} title={t(c.enabled ? "toggleDisable" : "toggleEnable")} className={c.enabled ? "switch on" : "switch"} onClick={() => void toggle(c)} disabled={busyId !== null}><span /></button>
                        <button type="button" className="icon-btn" title={t("accessSettings")} aria-label={`${t("accessSettings")} — ${c.name}`} onClick={() => { setActionError(""); setDialog({ kind: "access", client: c }); }} disabled={busyId !== null}><IconTune size={17} /></button>
                        <button type="button" className="icon-btn" title={t("downloadBundle")} aria-label={`${t("downloadBundle")} — ${c.name}`} onClick={() => void download(c)} disabled={busyId !== null}>{rowBusy ? <span className="spinner small" /> : <IconDownload size={17} />}</button>
                        <button type="button" className="icon-btn" title={t("rotate")} aria-label={`${t("rotate")} — ${c.name}`} onClick={() => { setActionError(""); setDialog({ kind: "rotate", client: c }); }} disabled={busyId !== null}><IconKey size={17} /></button>
                        <button type="button" className="icon-btn danger" title={t("delete")} aria-label={`${t("delete")} — ${c.name}`} onClick={() => { setActionError(""); setDialog({ kind: "delete", client: c }); }} disabled={busyId !== null}><IconTrash size={17} /></button>
                      </div>}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
      {dialog?.kind === "create" && <CreateDialog t={t} onClose={() => setDialog(null)} onCreated={onCreated} onUnauthorized={onUnauthorized} />}
      {dialog?.kind === "secret" && <SecretDialog data={dialog.data} rotated={dialog.rotated} locale={locale} t={t} onUnauthorized={onUnauthorized} onClose={() => setDialog(null)} />}
      {dialog?.kind === "access" && <AccessDialog client={dialog.client} locale={locale} t={t} onUnauthorized={onUnauthorized} onClose={() => setDialog(null)} onSaved={updated => { setClients(prev => prev ? prev.map(item => item.id === updated.id ? updated : item) : prev); setDialog(null); }} />}
      {dialog?.kind === "rotate" && <ConfirmDialog title={t("rotateTitle")} confirmLabel={t("rotateSubmit")} busyLabel={t("rotating")} cancelLabel={t("cancel")} busy={busyId === dialog.client.id} onClose={() => setDialog(null)} onConfirm={() => void confirmRotate(dialog.client)}>
        <p>{t("rotateDesc", { name: dialog.client.name })}</p><div className="confirm-detail">{t("rotateDetail")}</div>
      </ConfirmDialog>}
      {dialog?.kind === "delete" && <ConfirmDialog title={t("deleteTitle")} confirmLabel={t("deleteSubmit")} busyLabel={t("deleting")} cancelLabel={t("cancel")} danger busy={busyId === dialog.client.id} onClose={() => setDialog(null)} onConfirm={() => void confirmDelete(dialog.client)}>
        <p>{t("deleteDesc", { name: dialog.client.name })}</p>
      </ConfirmDialog>}
    </div>
  );
}

function Modal({ children, onClose, labelledBy, narrow }: { children: ReactNode; onClose: () => void; labelledBy: string; narrow?: boolean }) {
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => { if (e.key === "Escape") onClose(); };
    document.addEventListener("keydown", onKey);
    const before = document.body.style.overflow;
    document.body.style.overflow = "hidden";
    return () => { document.removeEventListener("keydown", onKey); document.body.style.overflow = before; };
  }, [onClose]);
  return (
    <div className="modal-layer" onMouseDown={e => { if (e.target === e.currentTarget) onClose(); }}>
      <div className={narrow ? "modal narrow" : "modal"} role="dialog" aria-modal="true" aria-labelledby={labelledBy}>{children}</div>
    </div>
  );
}

function CreateDialog({ t, onClose, onCreated, onUnauthorized }: { t: T; onClose: () => void; onCreated: (data: CreatedClient) => void; onUnauthorized: () => void }) {
  const [name, setName] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const title = "create-dialog-title";
  async function submit(e: FormEvent) {
    e.preventDefault();
    const trimmed = name.trim();
    if (trimmed.length < 1 || trimmed.length > 48) { setError(t("nameRequired")); return; }
    setBusy(true); setError("");
    try { onCreated(await api.createClient(trimmed)); }
    catch (err) {
      if (err instanceof ApiError && err.status === 401) { onUnauthorized(); return; }
      setError(t("createFailed"));
    } finally { setBusy(false); }
  }
  return (
    <Modal onClose={() => { if (!busy) onClose(); }} labelledBy={title} narrow>
      <form onSubmit={submit}>
        <div className="modal-head"><div className="modal-icon"><IconPlus size={21} /></div><div><h2 id={title}>{t("createTitle")}</h2><p>{t("createDesc")}</p></div></div>
        <label htmlFor="client-name" className="field-label">{t("nameLabel")}</label>
        <input id="client-name" className="text-input" autoFocus value={name} onChange={e => { setName(e.target.value); setError(""); }} placeholder={t("namePlaceholder")} maxLength={48} disabled={busy} autoComplete="off" />
        {error && <div className="form-error" role="alert">{error}</div>}
        <div className="modal-actions"><button type="button" className="btn ghost" onClick={onClose} disabled={busy}>{t("cancel")}</button><button type="submit" className="btn primary" disabled={busy || !name.trim()}>{busy ? <span className="spinner small dark" /> : <IconKey size={16} />}{t(busy ? "creating" : "createSubmit")}</button></div>
      </form>
    </Modal>
  );
}

function ConfirmDialog({ title, children, confirmLabel, busyLabel, cancelLabel, busy, danger, onClose, onConfirm }: { title: string; children: ReactNode; confirmLabel: string; busyLabel: string; cancelLabel: string; busy: boolean; danger?: boolean; onClose: () => void; onConfirm: () => void }) {
  const id = "confirm-dialog-title";
  return (
    <Modal onClose={() => { if (!busy) onClose(); }} labelledBy={id} narrow>
      <div className="modal-head"><div className={danger ? "modal-icon danger" : "modal-icon"}>{danger ? <IconTrash size={21} /> : <IconKey size={21} />}</div><div><h2 id={id}>{title}</h2>{children}</div></div>
      <div className="modal-actions">
        <button type="button" className="btn ghost" onClick={onClose} disabled={busy}>{cancelLabel}</button>
        <button type="button" className={danger ? "btn danger-btn" : "btn primary"} onClick={onConfirm} disabled={busy}>
          {busy ? <span className="spinner small dark" /> : danger ? <IconTrash size={16} /> : <IconKey size={16} />}
          {busy ? busyLabel : confirmLabel}
        </button>
      </div>
    </Modal>
  );
}

function AccessDialog({ client, locale, t, onUnauthorized, onClose, onSaved }: { client: Client; locale: Locale; t: T; onUnauthorized: () => void; onClose: () => void; onSaved: (client: Client) => void }) {
  const initialMax = client.max_devices === 0 ? "" : String(client.max_devices);
  const initialExpiry = toDateTimeInput(client.expires_at);
  const initialQuota = quotaInputFromBytes(client.traffic_quota_bytes ?? 0);
  const initialRate = rateInputFromBytes(client.traffic_rate_bytes_per_sec ?? 0);
  const [maxInput, setMaxInput] = useState(initialMax);
  const [expiryInput, setExpiryInput] = useState(initialExpiry);
  const [quotaInput, setQuotaInput] = useState(initialQuota);
  const [rateInput, setRateInput] = useState(initialRate);
  const [busy, setBusy] = useState(false);
  const [resetting, setResetting] = useState(false);
  const [error, setError] = useState("");
  const title = "access-dialog-title";
  const locked = busy || resetting;
  const dirty = maxInput.trim() !== initialMax || expiryInput !== initialExpiry || quotaInput.trim() !== initialQuota || rateInput.trim() !== initialRate;
  const stateClass = !client.enabled ? "paused" : client.expired ? "expired" : client.online > 0 ? "online" : "offline";
  const quota = client.traffic_quota_bytes ?? 0;
  const quotaUsed = client.traffic_used_bytes ?? 0;
  const quotaExhausted = client.traffic_quota_exhausted || (quota > 0 && quotaUsed >= quota);
  const quotaPercent = quota > 0 ? Math.min(100, quotaUsed / quota * 100) : 0;
  const remaining = Math.max(0, quota - quotaUsed);
  const over = Math.max(0, quotaUsed - quota);
  const quotaState = quota === 0 ? t("accessQuotaUnlimited") : quotaExhausted
    ? (over > 0 ? t("accessQuotaOver", { amount: formatBytes(over, locale) }) : t("accessQuotaExhausted"))
    : t("accessQuotaRemaining", { amount: formatBytes(remaining, locale) });

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (locked) return;
    const limit = parseSessionLimit(maxInput);
    if (limit === null) { setError(t("accessInvalidLimit")); return; }
    const quotaBytes = parseQuotaGiB(quotaInput);
    if (quotaBytes === null) { setError(t("accessQuotaInvalid")); return; }
    const rateBytes = parseRateMiB(rateInput);
    if (rateBytes === null) { setError(t("accessRateInvalid")); return; }
    let expires: string | null | undefined;
    if (expiryInput !== initialExpiry) {
      if (expiryInput === "") expires = null;
      else {
        const parsed = new Date(expiryInput);
        if (Number.isNaN(parsed.getTime())) { setError(t("accessInvalidExpiry")); return; }
        try { expires = parsed.toISOString(); }
        catch { setError(t("accessInvalidExpiry")); return; }
      }
    }
    const patch: ClientUpdate = {};
    if (limit !== client.max_devices) patch.max_devices = limit;
    if (expires !== undefined) patch.expires_at = expires;
    if (quotaInput.trim() !== initialQuota) patch.traffic_quota_bytes = quotaBytes;
    if (rateInput.trim() !== initialRate) patch.traffic_rate_bytes_per_sec = rateBytes;
    if (Object.keys(patch).length === 0) { onClose(); return; }
    setBusy(true); setError("");
    try { onSaved(await api.updateClient(client.id, patch)); }
    catch (err) {
      if (err instanceof ApiError && err.status === 401) { onUnauthorized(); return; }
      setError(t("accessFailed"));
    } finally { setBusy(false); }
  }

  async function resetUsage() {
    if (locked || client.online > 0) return;
    setResetting(true); setError("");
    try { onSaved(await api.resetClientTraffic(client.id)); }
    catch (err) {
      if (err instanceof ApiError && err.status === 401) { onUnauthorized(); return; }
      setError(t(err instanceof ApiError && err.status === 409 ? "accessQuotaResetOnline" : "accessQuotaResetFailed"));
    } finally { setResetting(false); }
  }

  return (
    <Modal onClose={() => { if (!locked) onClose(); }} labelledBy={title}>
      <form className="access-form" onSubmit={submit} noValidate>
        <div className="modal-head"><div className="modal-icon"><IconTune size={21} /></div><div><h2 id={title}>{t("accessTitle")}</h2><p>{t("accessDesc", { name: client.name })}</p></div></div>
        <div className="access-current"><span className={`status-dot ${stateClass}`} /><span>{t("accessCurrent", { online: String(client.online) })}</span></div>
        <div className={quotaExhausted ? "access-quota exhausted" : "access-quota"}>
          <div className="access-quota-head"><span>{t("accessQuotaUsage")}</span><b>{formatBytes(quotaUsed, locale)}{quota > 0 ? ` / ${formatBytes(quota, locale)}` : ""}</b></div>
          {quota > 0 && <div className="quota-meter" role="progressbar" aria-label={t("accessQuotaMeter")} aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.round(quotaPercent)} aria-valuetext={`${formatBytes(quotaUsed, locale)} / ${formatBytes(quota, locale)}`}><span style={{ width: `${quotaPercent}%` }} /></div>}
          <p className="access-quota-state">{quotaState}</p>
        </div>
        <div className="access-field">
          <label htmlFor="access-session-limit" className="field-label">{t("accessLimitLabel")}</label>
          <input id="access-session-limit" className="text-input" inputMode="numeric" autoComplete="off" spellCheck={false} autoFocus value={maxInput} onChange={e => { setMaxInput(e.target.value); setError(""); }} placeholder={t("accessLimitPlaceholder")} disabled={locked} aria-describedby="access-limit-hint" />
          <p id="access-limit-hint" className="field-hint">{t("accessLimitHint")}</p>
        </div>
        <div className="access-field">
          <label htmlFor="access-expiry" className="field-label">{t("accessExpiryLabel")}</label>
          <input id="access-expiry" className="text-input" type="datetime-local" step={60} value={expiryInput} onChange={e => { setExpiryInput(e.target.value); setError(""); }} disabled={locked} aria-describedby="access-expiry-hint" />
          <p id="access-expiry-hint" className="field-hint">{t("accessExpiryHint")}</p>
        </div>
        <div className="access-field">
          <label htmlFor="access-quota" className="field-label">{t("accessQuotaLabel")}</label>
          <input id="access-quota" className="text-input" inputMode="decimal" autoComplete="off" spellCheck={false} value={quotaInput} onChange={e => { setQuotaInput(e.target.value); setError(""); }} placeholder={t("accessQuotaPlaceholder")} disabled={locked} aria-describedby="access-quota-hint" />
          <p id="access-quota-hint" className="field-hint">{t("accessQuotaHint")}</p>
        </div>
        <div className="access-field">
          <label htmlFor="access-rate" className="field-label">{t("accessRateLabel")}</label>
          <input id="access-rate" className="text-input" inputMode="decimal" autoComplete="off" spellCheck={false} value={rateInput} onChange={e => { setRateInput(e.target.value); setError(""); }} placeholder={t("accessRatePlaceholder")} disabled={locked} aria-describedby="access-rate-hint" />
          <p id="access-rate-hint" className="field-hint">{t("accessRateHint")}</p>
        </div>
        <div className="access-note">{t("accessPolicyNote")}</div>
        {error && <div className="form-error" role="alert">{error}</div>}
        <div className="modal-actions">
          <button type="button" className="btn ghost quota-reset" title={`${t("accessQuotaResetHint")}${client.online > 0 ? ` ${t("accessQuotaResetOnline")}` : ""}`} onClick={() => void resetUsage()} disabled={locked || client.online > 0}>{resetting ? <span className="spinner small" /> : <IconRefresh size={15} />}{t(resetting ? "accessQuotaResetting" : "accessQuotaReset")}</button>
          <button type="button" className="btn ghost" onClick={onClose} disabled={locked}>{t("cancel")}</button>
          <button type="submit" className="btn primary" disabled={locked || !dirty}>{busy ? <span className="spinner small dark" /> : <IconCheck size={16} />}{t(busy ? "accessSaving" : "accessSave")}</button>
        </div>
      </form>
    </Modal>
  );
}

function SecretDialog({ data, rotated, locale, t, onUnauthorized, onClose }: { data: CreatedClient; rotated: boolean; locale: Locale; t: T; onUnauthorized: () => void; onClose: () => void }) {
  const [downloading, setDownloading] = useState(false);
  const [error, setError] = useState("");
  const [copied, setCopied] = useState(false);
  const id = "secret-dialog-title";
  async function download() {
    setDownloading(true); setError("");
    try { saveBlob(await api.bundle(data.client.id), fileNameFor(data.client.id)); }
    catch (err) {
      if (err instanceof ApiError && err.status === 401) { onUnauthorized(); return; }
      setError(t("bundleFailed"));
    } finally { setDownloading(false); }
  }
  async function copySeed() { try { await copyValue(data.private_key_seed); setCopied(true); window.setTimeout(() => setCopied(false), 1500); } catch { /* ignore */ } }
  const secretState = !data.client.enabled ? "paused" : data.client.expired ? "expired" : "online";
  return (
    <Modal onClose={() => { if (!downloading) onClose(); }} labelledBy={id}>
      <div className="success-mark"><IconCheck size={25} /></div>
      <h2 id={id} className="center-title">{t(rotated ? "rotatedTitle" : "issuedTitle")}</h2>
      <p className="center-desc">{t("issuedDesc")}</p>
      <div className="secret-card">
        <div className="secret-head"><span className="client-avatar mint">{data.client.name.slice(0, 1).toUpperCase()}</span><div><strong>{data.client.name}</strong><span className={secretState === "online" ? "status-inline" : `status-inline ${secretState}`}><i className={`status-dot ${secretState}`} />{t(secretState === "online" ? "statusOnline" : secretState === "expired" ? "statusExpired" : "statusPaused")}</span></div></div>
        <div className="secret-field"><label>{t("clientIdLabel")}</label><code>{data.client.id}</code></div>
        <div className="secret-field"><label>{t("seedLabel")}</label><div className="seed-row"><code>{data.private_key_seed}</code><button type="button" onClick={() => void copySeed()} aria-label={t("copy")} title={t("copy")}>{copied ? <IconCheck size={16} /> : <IconCopy size={16} />}</button></div></div>
      </div>
      {error && <div className="form-error" role="alert">{error}</div>}
      <div className="modal-actions spread">
        <button type="button" className="btn ghost" onClick={onClose} disabled={downloading}>{t("done")}</button>
        <button type="button" className="btn primary" onClick={() => void download()} disabled={downloading}>{downloading ? <span className="spinner small dark" /> : <IconDownload size={17} />}{t(downloading ? "downloading" : "downloadZip")}</button>
      </div>
      <div className="secret-foot">{formatBytes(data.private_key_seed.length, locale)} seed · Ed25519</div>
    </Modal>
  );
}
