import { useEffect, useState, type FormEvent } from "react";
import { ApiError, api } from "./api";
import { formatBytes } from "./format";
import { IconCheck, IconShield } from "./icons";
import type { MessageKey } from "./i18n";
import type {
  Locale, TransportConfig, TransportFingerprint, TransportMode, TransportUpdate, TransportUsage
} from "./types";

type Translate = (key: MessageKey, vars?: Record<string, string | number>) => string;

const MODES: { id: TransportMode; label: string; description: MessageKey }[] = [
  { id: "https", label: "HTTPS · H2", description: "transportModeHttpsDesc" },
  { id: "grpc", label: "gRPC · H2", description: "transportModeGrpcDesc" },
  { id: "ws", label: "WSS · WS", description: "transportModeWsDesc" },
  { id: "httpupgrade", label: "HTTP Upgrade", description: "transportModeHttpupgradeDesc" },
  { id: "quic", label: "QUIC · UDP", description: "transportModeQuicDesc" }
];

const FINGERPRINTS: { id: TransportFingerprint; label: string }[] = [
  { id: "golang", label: "Go crypto/tls" },
  { id: "chrome", label: "Chrome" },
  { id: "firefox", label: "Firefox" },
  { id: "safari", label: "Safari" },
  { id: "edge", label: "Edge" },
  { id: "ios", label: "iOS" }
];

export const MODE_LABELS: Record<TransportMode, string> = {
  https: "HTTPS",
  grpc: "gRPC",
  ws: "WebSocket",
  httpupgrade: "HTTP Upgrade",
  quic: "QUIC"
};

interface TransportPanelProps {
  locale: Locale;
  transport: TransportConfig;
  usage: TransportUsage[];
  t: Translate;
  onUpdated: (next: TransportUpdate) => void;
  onUnauthorized: () => void;
}

export function TransportPanel({ locale, transport, usage, t, onUpdated, onUnauthorized }: TransportPanelProps) {
  const [draft, setDraft] = useState<TransportConfig>(transport);
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState("");
  const [error, setError] = useState("");

  useEffect(() => {
    setDraft({
      mode: transport.mode,
      path: transport.path,
      fingerprint: transport.fingerprint,
      padding_blocks: transport.padding_blocks ?? 0,
      idle_cover_ms: transport.idle_cover_ms ?? 0
    });
  }, [transport.mode, transport.path, transport.fingerprint, transport.padding_blocks, transport.idle_cover_ms]);

  const dirty = draft.mode !== transport.mode || draft.path !== transport.path || draft.fingerprint !== transport.fingerprint
    || draft.padding_blocks !== (transport.padding_blocks ?? 0) || draft.idle_cover_ms !== (transport.idle_cover_ms ?? 0);

  function edit(patch: Partial<TransportConfig>) {
    setDraft(current => ({ ...current, ...patch }));
    setNotice("");
    setError("");
  }

  async function apply(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const path = draft.path.trim();
    if (!path.startsWith("/") || /\s|[?#]/.test(path)) {
      setNotice("");
      setError(t("transportInvalid"));
      return;
    }
    if (!Number.isInteger(draft.padding_blocks) || draft.padding_blocks < 0 || draft.padding_blocks > 64
      || !Number.isInteger(draft.idle_cover_ms) || (draft.idle_cover_ms !== 0 && (draft.idle_cover_ms < 100 || draft.idle_cover_ms > 60000))) {
      setNotice("");
      setError(t("shapingInvalid"));
      return;
    }
    setBusy(true);
    setNotice("");
    setError("");
    try {
      const next = await api.updateTransport({
        mode: draft.mode,
        path,
        fingerprint: draft.fingerprint,
        padding_blocks: draft.padding_blocks,
        idle_cover_ms: draft.idle_cover_ms
      });
      setDraft({ ...next.transport });
      onUpdated(next);
      setNotice(t("transportApplied"));
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        onUnauthorized();
        return;
      }
      setError(err instanceof ApiError ? `${t("transportFailed")} ${err.message}` : t("networkError"));
    } finally {
      setBusy(false);
    }
  }

  return (
    <section className="card transport-card">
      <div className="card-head transport-head">
        <div>
          <div className="card-kicker"><IconShield size={16} />{t("transportTitle")}</div>
          <p>{t("transportDesc")}</p>
        </div>
        <span className="soft-badge">{t("transportLive", { mode: MODE_LABELS[transport.mode] })}</span>
      </div>
      <div className="transport-grid">
        <form className="transport-form" onSubmit={event => void apply(event)}>
          <fieldset className="transport-fieldset">
            <legend className="field-label">{t("transportMode")}</legend>
            <div className="transport-modes" role="radiogroup" aria-label={t("transportMode")}>
              {MODES.map(mode => (
                <button
                  key={mode.id}
                  type="button"
                  role="radio"
                  aria-checked={draft.mode === mode.id}
                  className={draft.mode === mode.id ? "transport-mode active" : "transport-mode"}
                  onClick={() => edit(mode.id === "quic" ? { mode: mode.id, fingerprint: "golang" } : { mode: mode.id })}
                  disabled={busy}
                >
                  <span className="transport-mode-top"><code>{mode.label}</code><span className="transport-radio" /></span>
                  <small>{t(mode.description)}</small>
                </button>
              ))}
            </div>
          </fieldset>
          <div className="transport-inputs">
            <label className="transport-control">
              <span className="field-label">{t("transportPath")}</span>
              <input
                className="text-input mono-value"
                value={draft.path}
                onChange={event => edit({ path: event.target.value })}
                spellCheck={false}
                autoComplete="off"
                autoCapitalize="off"
                maxLength={1024}
                disabled={busy}
              />
              <small>{t("transportPathHint")}</small>
            </label>
            <label className="transport-control">
              <span className="field-label">{t("transportFingerprint")}</span>
              <select
                className="text-input transport-select"
                value={draft.fingerprint}
                onChange={event => edit({ fingerprint: event.target.value as TransportFingerprint })}
                disabled={busy}
              >
                {FINGERPRINTS.map(fp => <option key={fp.id} value={fp.id} disabled={draft.mode === "quic" && fp.id !== "golang"}>{fp.label}</option>)}
              </select>
              <small>{t(draft.mode === "quic" ? "transportQuicFingerprintHint" : "transportFingerprintHint")}</small>
            </label>
          </div>
          <fieldset className="transport-fieldset shaping-fieldset">
            <legend className="field-label">{t("shapingTitle")}</legend>
            <p className="shaping-desc">{t("shapingDesc")}</p>
            <div className="transport-inputs">
              <label className="transport-control">
                <span className="field-label">{t("shapingPadding")}</span>
                <input
                  className="text-input mono-value"
                  type="number"
                  inputMode="numeric"
                  min={0}
                  max={64}
                  step={1}
                  value={draft.padding_blocks}
                  onChange={event => edit({ padding_blocks: Number(event.target.value) })}
                  disabled={busy}
                />
                <small>{t("shapingPaddingHint")}</small>
              </label>
              <label className="transport-control">
                <span className="field-label">{t("shapingCover")}</span>
                <input
                  className="text-input mono-value"
                  type="number"
                  inputMode="numeric"
                  min={0}
                  max={60000}
                  step={100}
                  value={draft.idle_cover_ms}
                  onChange={event => edit({ idle_cover_ms: Number(event.target.value) })}
                  disabled={busy}
                />
                <small>{t("shapingCoverHint")}</small>
              </label>
            </div>
          </fieldset>
          <div className="transport-actions">
            <button type="submit" className="btn primary" disabled={busy}>
              {busy && <span className="spinner small dark" />}
              {t(busy ? "transportApplying" : "transportApply")}
            </button>
            {dirty && !busy && <span className="transport-dirty">{t("transportUnsaved")}</span>}
          </div>
          {notice && <div className="transport-notice" role="status"><IconCheck size={15} /><span>{notice}</span></div>}
          {error && <div className="inline-error transport-error" role="alert">{error}</div>}
        </form>
        <aside className="transport-side">
          <div className="field-label">{t("transportUsageTitle")}</div>
          <div className="transport-usage">
            {usage.map(row => (
              <div key={row.mode} className={row.mode === transport.mode ? "transport-usage-row active" : "transport-usage-row"}>
                <div className="transport-usage-head">
                  <span className="transport-usage-name">{MODE_LABELS[row.mode]}</span>
                  <span className="transport-usage-sessions"><strong>{row.accepted}</strong> {t("transportAccepted")}<i aria-hidden="true">·</i><b>{row.active}</b> {t("transportActive")}</span>
                </div>
                <div className="transport-usage-measures">
                  <div className="transport-usage-measure is-payload">
                    <span>{t("transportPayloadMetric")}</span>
                    <b title={`${t("trafficToClients")} · ${t("trafficPayload")}`} aria-label={`${t("trafficToClients")} ${formatBytes(row.payload_tx_bytes ?? 0, locale)}`}><i aria-hidden="true">↓</i>{formatBytes(row.payload_tx_bytes ?? 0, locale)}</b>
                    <b title={`${t("trafficFromClients")} · ${t("trafficPayload")}`} aria-label={`${t("trafficFromClients")} ${formatBytes(row.payload_rx_bytes ?? 0, locale)}`}><i aria-hidden="true">↑</i>{formatBytes(row.payload_rx_bytes ?? 0, locale)}</b>
                  </div>
                  <div className="transport-usage-measure is-overhead">
                    <span>{t("transportOverheadMetric")}</span>
                    <b title={`${t("trafficToClients")} · ${t("trafficOverhead")}`} aria-label={`${t("trafficToClients")} ${formatBytes(row.overhead_tx_bytes ?? 0, locale)}`}><i aria-hidden="true">↓</i>{formatBytes(row.overhead_tx_bytes ?? 0, locale)}</b>
                    <b title={`${t("trafficFromClients")} · ${t("trafficOverhead")}`} aria-label={`${t("trafficFromClients")} ${formatBytes(row.overhead_rx_bytes ?? 0, locale)}`}><i aria-hidden="true">↑</i>{formatBytes(row.overhead_rx_bytes ?? 0, locale)}</b>
                  </div>
                </div>
              </div>
            ))}
          </div>
          <p className="transport-accounting-note">{t("transportAccountingHint")}</p>
          <p className="transport-note">{t("transportNote")}</p>
        </aside>
      </div>
    </section>
  );
}
