import { useEffect, useState, type FormEvent } from "react";
import { ApiError, api } from "./api";
import { formatBytes } from "./format";
import { IconCheck, IconShield } from "./icons";
import type { MessageKey } from "./i18n";
import type {
  Locale, QUICPacketObfuscation, TrafficProfile, TransportConfig, TransportFingerprint, TransportMode, TransportUpdate, TransportUsage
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

function draftFromTransport(transport: TransportConfig): TransportConfig {
  const profile: TrafficProfile = transport.lc_traffic_profile === "browser" ? "browser" : "legacy";
  return {
    ...transport,
    lc_tls_hybrid_pq: transport.lc_tls_hybrid_pq ?? false,
    lc_inner_hybrid_pq: transport.lc_inner_hybrid_pq ?? false,
    lc_traffic_profile: profile,
    lc_jitter_ms: transport.lc_jitter_ms ?? (profile === "browser" ? 4 : 0),
    lc_chaff_burst: transport.lc_chaff_burst ?? (profile === "browser" ? 3 : 0),
    lc_opening_padding: transport.lc_opening_padding ?? (profile === "browser" ? 3 : 0),
    padding_blocks: transport.padding_blocks ?? 0,
    idle_cover_ms: transport.idle_cover_ms ?? 0,
    lc_quic_packet_obfuscation: transport.lc_quic_packet_obfuscation ?? "none",
    lc_quic_packet_password: transport.lc_quic_packet_password ?? "",
    lc_quic_datagrams: transport.lc_quic_datagrams ?? false,
    lc_quic_datagram_fragment_size: transport.lc_quic_datagram_fragment_size ?? 0,
    lc_quic_datagram_fragment_redundancy: transport.lc_quic_datagram_fragment_redundancy ?? 0,
    lc_quic_datagram_padding: transport.lc_quic_datagram_padding ?? false,
    lc_quic_datagram_fec: transport.lc_quic_datagram_fec ?? false,
    lc_quic_datagram_jitter_ms: transport.lc_quic_datagram_jitter_ms ?? 0
  };
}

export function TransportPanel({ locale, transport, usage, t, onUpdated, onUnauthorized }: TransportPanelProps) {
  const [draft, setDraft] = useState<TransportConfig>(() => draftFromTransport(transport));
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState("");
  const [error, setError] = useState("");
  const shapingProfile: TrafficProfile = draft.lc_traffic_profile === "browser" ? "browser" : "legacy";
  const browserShaping = shapingProfile === "browser";

  useEffect(() => {
    setDraft(draftFromTransport(transport));
  }, [transport.mode, transport.path, transport.fingerprint, transport.lc_tls_hybrid_pq, transport.lc_inner_hybrid_pq, transport.padding_blocks, transport.idle_cover_ms,
    transport.lc_traffic_profile, transport.lc_jitter_ms, transport.lc_chaff_burst, transport.lc_opening_padding,
    transport.lc_quic_packet_obfuscation, transport.lc_quic_packet_password, transport.lc_quic_datagrams,
    transport.lc_quic_datagram_fragment_size, transport.lc_quic_datagram_fragment_redundancy, transport.lc_quic_datagram_padding,
    transport.lc_quic_datagram_fec,
    transport.lc_quic_datagram_jitter_ms]);

  const dirty = draft.mode !== transport.mode || draft.path !== transport.path || draft.fingerprint !== transport.fingerprint
    || (draft.lc_tls_hybrid_pq ?? false) !== (transport.lc_tls_hybrid_pq ?? false)
    || (draft.lc_inner_hybrid_pq ?? false) !== (transport.lc_inner_hybrid_pq ?? false)
    || draft.padding_blocks !== (transport.padding_blocks ?? 0) || draft.idle_cover_ms !== (transport.idle_cover_ms ?? 0)
    || shapingProfile !== (transport.lc_traffic_profile === "browser" ? "browser" : "legacy")
    || (draft.lc_jitter_ms ?? 0) !== (transport.lc_jitter_ms ?? 0)
    || (draft.lc_chaff_burst ?? 0) !== (transport.lc_chaff_burst ?? 0)
    || (draft.lc_opening_padding ?? 0) !== (transport.lc_opening_padding ?? 0)
    || draft.lc_quic_packet_obfuscation !== (transport.lc_quic_packet_obfuscation ?? "none")
    || draft.lc_quic_packet_password !== (transport.lc_quic_packet_password ?? "")
    || (draft.lc_quic_datagrams ?? false) !== (transport.lc_quic_datagrams ?? false)
    || (draft.lc_quic_datagram_fragment_size ?? 0) !== (transport.lc_quic_datagram_fragment_size ?? 0)
    || (draft.lc_quic_datagram_fragment_redundancy ?? 0) !== (transport.lc_quic_datagram_fragment_redundancy ?? 0)
    || (draft.lc_quic_datagram_padding ?? false) !== (transport.lc_quic_datagram_padding ?? false)
    || (draft.lc_quic_datagram_fec ?? false) !== (transport.lc_quic_datagram_fec ?? false)
    || (draft.lc_quic_datagram_jitter_ms ?? 0) !== (transport.lc_quic_datagram_jitter_ms ?? 0);

  function edit(patch: Partial<TransportConfig>) {
    setDraft(current => ({ ...current, ...patch }));
    setNotice("");
    setError("");
  }

  function chooseShapingProfile(profile: TrafficProfile) {
    if (profile === "browser") {
      // The relay fills zero-valued browser fields with these defaults.
      // Show the same values in the draft so saving does not surprise the admin.
      edit({
        lc_traffic_profile: "browser",
        padding_blocks: draft.padding_blocks === 0 ? 12 : draft.padding_blocks,
        idle_cover_ms: draft.idle_cover_ms === 0 ? 1800 : draft.idle_cover_ms,
        lc_jitter_ms: (draft.lc_jitter_ms ?? 0) === 0 ? 4 : (draft.lc_jitter_ms ?? 4),
        lc_chaff_burst: (draft.lc_chaff_burst ?? 0) === 0 ? 3 : (draft.lc_chaff_burst ?? 3),
        lc_opening_padding: (draft.lc_opening_padding ?? 0) === 0 ? 3 : (draft.lc_opening_padding ?? 3)
      });
      return;
    }
    // Legacy preserves the older wire format and rejects browser-only fields.
    edit({ lc_traffic_profile: "legacy", lc_jitter_ms: 0, lc_chaff_burst: 0, lc_opening_padding: 0 });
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
    const profile: TrafficProfile = draft.lc_traffic_profile === "browser" ? "browser" : "legacy";
    const jitter = profile === "browser" ? (draft.lc_jitter_ms ?? 0) : 0;
    const chaff = profile === "browser" ? (draft.lc_chaff_burst ?? 0) : 0;
    const opening = profile === "browser" ? (draft.lc_opening_padding ?? 0) : 0;
    if (profile === "browser" && (
      draft.padding_blocks < 1 || draft.padding_blocks > 64
      || draft.idle_cover_ms < 100 || draft.idle_cover_ms > 60000
      || !Number.isInteger(jitter) || jitter < 1 || jitter > 500
      || !Number.isInteger(chaff) || chaff < 1 || chaff > 16
      || !Number.isInteger(opening) || opening < 1 || opening > 8
    )) {
      setNotice("");
      setError(t("shapingBrowserInvalid"));
      return;
    }
    const envelope = draft.mode === "quic" ? (draft.lc_quic_packet_obfuscation ?? "none") : "none";
    const nativeEnvelope = envelope === "salamander-native";
    const packetPassword = envelope === "none" ? "" : (draft.lc_quic_packet_password ?? "").trim();
    if (envelope === "salamander") {
      const passwordBytes = new TextEncoder().encode(packetPassword).length;
      if (passwordBytes < 16 || passwordBytes > 128) {
        setNotice("");
        setError(t("quicPacketInvalid"));
        return;
      }
    }
    if (nativeEnvelope) {
      const pskBytes = new TextEncoder().encode(packetPassword).length;
      if (pskBytes < 4 || pskBytes > 1024) {
        setNotice("");
        setError(t("quicNativePacketInvalid"));
        return;
      }
    }
    const fragmentSize = draft.lc_quic_datagram_fragment_size ?? 0;
    if (!Number.isInteger(fragmentSize) || (fragmentSize !== 0 && (fragmentSize < 128 || fragmentSize > 1200))) {
      setNotice("");
      setError(t("quicFragmentInvalid"));
      return;
    }
    const redundancy = draft.lc_quic_datagram_fragment_redundancy ?? 0;
    if (!Number.isInteger(redundancy) || redundancy < 0 || redundancy > 2 || (fragmentSize === 0 && redundancy !== 0)) {
      setNotice("");
      setError(t("quicRedundancyInvalid"));
      return;
    }
    const nativeDatagrams = draft.mode === "quic" && (draft.lc_quic_datagrams ?? false);
    const datagramPadding = draft.lc_quic_datagram_padding ?? false;
    if (datagramPadding && (fragmentSize < 134 || fragmentSize > 1200)) {
      setNotice("");
      setError(t("quicPaddingInvalid"));
      return;
    }
    const datagramJitter = draft.lc_quic_datagram_jitter_ms ?? 0;
    if (!Number.isInteger(datagramJitter) || datagramJitter < 0 || datagramJitter > 500 || (datagramJitter !== 0 && !nativeDatagrams)) {
      setNotice("");
      setError(t("quicJitterInvalid"));
      return;
    }
    const datagramFEC = draft.lc_quic_datagram_fec ?? false;
    if (datagramFEC && (!nativeDatagrams || fragmentSize === 0)) {
      setNotice("");
      setError(t("quicFECInvalid"));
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
        lc_tls_hybrid_pq: draft.lc_tls_hybrid_pq ?? false,
        lc_inner_hybrid_pq: draft.lc_inner_hybrid_pq ?? false,
        lc_traffic_profile: profile,
        lc_jitter_ms: jitter,
        lc_chaff_burst: chaff,
        lc_opening_padding: opening,
        padding_blocks: draft.padding_blocks,
        idle_cover_ms: draft.idle_cover_ms,
        lc_quic_packet_obfuscation: envelope,
        lc_quic_packet_password: packetPassword,
        lc_quic_datagrams: nativeDatagrams,
        lc_quic_datagram_fragment_size: nativeDatagrams ? fragmentSize : 0,
        lc_quic_datagram_fragment_redundancy: nativeDatagrams ? redundancy : 0,
        lc_quic_datagram_padding: nativeDatagrams ? datagramPadding : false,
        lc_quic_datagram_fec: nativeDatagrams ? datagramFEC : false,
        lc_quic_datagram_jitter_ms: nativeDatagrams ? datagramJitter : 0
      });
      setDraft(draftFromTransport(next.transport));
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
        <form className="transport-form" noValidate onSubmit={event => void apply(event)}>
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
                  onClick={() => edit(mode.id === "quic"
                    ? { mode: mode.id, fingerprint: "golang" }
                    : { mode: mode.id, lc_quic_packet_obfuscation: "none", lc_quic_packet_password: "", lc_quic_datagrams: false, lc_quic_datagram_fragment_size: 0, lc_quic_datagram_fragment_redundancy: 0, lc_quic_datagram_padding: false, lc_quic_datagram_fec: false, lc_quic_datagram_jitter_ms: 0 })}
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
                onChange={event => {
                  const fingerprint = event.target.value as TransportFingerprint;
                  edit({ fingerprint, ...(fingerprint === "golang" ? {} : { lc_tls_hybrid_pq: false }) });
                }}
                disabled={busy}
              >
                {FINGERPRINTS.map(fp => <option key={fp.id} value={fp.id} disabled={draft.mode === "quic" && fp.id !== "golang"}>{fp.label}</option>)}
              </select>
              <small>{t(draft.mode === "quic" ? "transportQuicFingerprintHint" : "transportFingerprintHint")}</small>
            </label>
          </div>
          <label className="native-datagram-option tls-hybrid-pq-option">
            <input
              className="tls-hybrid-pq-toggle"
              type="checkbox"
              checked={draft.lc_tls_hybrid_pq ?? false}
              onChange={event => edit({ lc_tls_hybrid_pq: event.target.checked })}
              disabled={busy || draft.fingerprint !== "golang"}
            />
            <span>{t("transportHybridPQ")}</span>
          </label>
          <small className="native-datagram-hint">{t("transportHybridPQHint")}</small>
          <label className="native-datagram-option inner-hybrid-pq-option">
            <input
              className="inner-hybrid-pq-toggle"
              type="checkbox"
              checked={draft.lc_inner_hybrid_pq ?? false}
              onChange={event => edit({ lc_inner_hybrid_pq: event.target.checked })}
              disabled={busy}
            />
            <span>{t("transportInnerHybridPQ")}</span>
          </label>
          <small className="native-datagram-hint">{t("transportInnerHybridPQHint")}</small>
          {draft.mode === "quic" && (
            <fieldset className="transport-fieldset quic-packet-fieldset">
              <legend className="field-label">{t("quicPacketTitle")}</legend>
              <p className="shaping-desc">{t("quicPacketDesc")}</p>
              <div className="transport-inputs">
                <label className="transport-control">
                  <span className="field-label">{t("quicPacketEnvelope")}</span>
                  <select
                    className="text-input transport-select quic-packet-select"
                    value={draft.lc_quic_packet_obfuscation ?? "none"}
                    onChange={event => {
                      const envelope = event.target.value as QUICPacketObfuscation;
                      edit(envelope === "none"
                        ? { lc_quic_packet_obfuscation: envelope, lc_quic_packet_password: "" }
                        : { lc_quic_packet_obfuscation: envelope });
                    }}
                    disabled={busy}
                  >
                    <option value="none">{t("quicPacketNone")}</option>
                    <option value="salamander">{t("quicPacketSalamander")}</option>
                    <option value="salamander-native">{t("quicPacketNativeSalamander")}</option>
                  </select>
                  <small>{t("quicPacketEnvelopeHint")}</small>
                </label>
                <label className="transport-control">
                  <span className="field-label">{t("quicPacketPassword")}</span>
                  <input
                    className="text-input mono-value quic-packet-password"
                    type="password"
                    value={draft.lc_quic_packet_password ?? ""}
                    onChange={event => edit({ lc_quic_packet_password: event.target.value })}
                    placeholder={t(draft.lc_quic_packet_obfuscation === "salamander-native" ? "quicNativePacketPasswordPlaceholder" : "quicPacketPasswordPlaceholder")}
                    spellCheck={false}
                    autoComplete="new-password"
                    maxLength={draft.lc_quic_packet_obfuscation === "salamander-native" ? 1024 : 128}
                    disabled={busy || (draft.lc_quic_packet_obfuscation ?? "none") === "none"}
                  />
                  <small>{t(draft.lc_quic_packet_obfuscation === "salamander-native" ? "quicNativePacketPasswordHint" : "quicPacketPasswordHint")}</small>
                </label>
              </div>
              <label className="native-datagram-option">
                <input
                  className="quic-datagram-toggle"
                  type="checkbox"
                  checked={draft.lc_quic_datagrams ?? false}
                  onChange={event => edit({ lc_quic_datagrams: event.target.checked, ...(event.target.checked ? {} : { lc_quic_datagram_fragment_size: 0, lc_quic_datagram_fragment_redundancy: 0, lc_quic_datagram_padding: false, lc_quic_datagram_fec: false, lc_quic_datagram_jitter_ms: 0 }) })}
                  disabled={busy}
                />
                <span>{t("quicNativeDatagrams")}</span>
              </label>
              <small className="native-datagram-hint">{t("quicNativeDatagramsHint")}</small>
              <label className="transport-control native-datagram-jitter">
                <span className="field-label">{t("quicDatagramJitter")}</span>
                <input
                  className="text-input mono-value quic-datagram-jitter"
                  type="number"
                  inputMode="numeric"
                  min={0}
                  max={500}
                  step={1}
                  value={draft.lc_quic_datagram_jitter_ms ?? 0}
                  onChange={event => edit({ lc_quic_datagram_jitter_ms: Number(event.target.value) })}
                  disabled={busy || !(draft.lc_quic_datagrams ?? false)}
                />
                <small>{t("quicDatagramJitterHint")}</small>
              </label>
              <label className="transport-control native-datagram-fragment">
                <span className="field-label">{t("quicDatagramFragmentSize")}</span>
                <input
                  className="text-input mono-value quic-datagram-fragment"
                  type="number"
                  inputMode="numeric"
                  min={0}
                  max={1200}
                  step={1}
                  value={draft.lc_quic_datagram_fragment_size ?? 0}
                  onChange={event => {
                    const nextSize = Number(event.target.value);
                    edit({ lc_quic_datagram_fragment_size: nextSize, ...(nextSize === 0 ? { lc_quic_datagram_fragment_redundancy: 0, lc_quic_datagram_fec: false } : {}), ...(nextSize < 134 || nextSize > 1200 ? { lc_quic_datagram_padding: false } : {}) });
                  }}
                  disabled={busy || !(draft.lc_quic_datagrams ?? false)}
                />
                <small>{t("quicDatagramFragmentHint")}</small>
              </label>
              <label className="transport-control native-datagram-fragment">
                <span className="field-label">{t("quicDatagramRedundancy")}</span>
                <select
                  className="text-input transport-select quic-datagram-redundancy"
                  value={draft.lc_quic_datagram_fragment_redundancy ?? 0}
                  onChange={event => edit({ lc_quic_datagram_fragment_redundancy: Number(event.target.value) })}
                  disabled={busy || !(draft.lc_quic_datagrams ?? false) || (draft.lc_quic_datagram_fragment_size ?? 0) === 0}
                >
                  <option value={0}>{t("quicRedundancyOne")}</option>
                  <option value={1}>{t("quicRedundancyTwo")}</option>
                  <option value={2}>{t("quicRedundancyThree")}</option>
                </select>
                <small>{t("quicRedundancyHint")}</small>
              </label>
              <label className="native-datagram-option">
                <input
                  className="quic-datagram-padding-toggle"
                  type="checkbox"
                  checked={draft.lc_quic_datagram_padding ?? false}
                  onChange={event => edit({ lc_quic_datagram_padding: event.target.checked })}
                  disabled={busy || !(draft.lc_quic_datagrams ?? false) || (draft.lc_quic_datagram_fragment_size ?? 0) < 134 || (draft.lc_quic_datagram_fragment_size ?? 0) > 1200}
                />
                <span>{t("quicDatagramPadding")}</span>
              </label>
              <small className="native-datagram-hint">{t("quicDatagramPaddingHint")}</small>
              <label className="native-datagram-option">
                <input
                  className="quic-datagram-fec-toggle"
                  type="checkbox"
                  checked={draft.lc_quic_datagram_fec ?? false}
                  onChange={event => edit({ lc_quic_datagram_fec: event.target.checked })}
                  disabled={busy || !(draft.lc_quic_datagrams ?? false) || (draft.lc_quic_datagram_fragment_size ?? 0) === 0}
                />
                <span>{t("quicDatagramFEC")}</span>
              </label>
              <small className="native-datagram-hint">{t("quicDatagramFECHint")}</small>
            </fieldset>
          )}
          <fieldset className="transport-fieldset shaping-fieldset">
            <legend className="field-label">{t("shapingTitle")}</legend>
            <p className="shaping-desc">{t("shapingDesc")}</p>
            <div className="transport-inputs">
              <label className="transport-control">
                <span className="field-label">{t("shapingProfile")}</span>
                <select
                  className="text-input transport-select shaping-profile-select"
                  value={shapingProfile}
                  onChange={event => chooseShapingProfile(event.target.value as TrafficProfile)}
                  disabled={busy}
                >
                  <option value="legacy">{t("shapingProfileLegacy")}</option>
                  <option value="browser">{t("shapingProfileBrowser")}</option>
                </select>
                <small>{t("shapingProfileHint")}</small>
              </label>
              <label className="transport-control">
                <span className="field-label">{t("shapingPadding")}</span>
                <input
                  className="text-input mono-value shaping-padding"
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
                  className="text-input mono-value shaping-idle-cover"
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
              <label className="transport-control shaping-browser-control">
                <span className="field-label">{t("shapingJitter")}</span>
                <input
                  className="text-input mono-value shaping-jitter"
                  type="number"
                  inputMode="numeric"
                  min={1}
                  max={500}
                  step={1}
                  value={draft.lc_jitter_ms ?? 0}
                  onChange={event => edit({ lc_jitter_ms: Number(event.target.value) })}
                  disabled={busy || !browserShaping}
                />
                <small>{t("shapingJitterHint")}</small>
              </label>
              <label className="transport-control shaping-browser-control">
                <span className="field-label">{t("shapingChaffBurst")}</span>
                <input
                  className="text-input mono-value shaping-chaff-burst"
                  type="number"
                  inputMode="numeric"
                  min={1}
                  max={16}
                  step={1}
                  value={draft.lc_chaff_burst ?? 0}
                  onChange={event => edit({ lc_chaff_burst: Number(event.target.value) })}
                  disabled={busy || !browserShaping}
                />
                <small>{t("shapingChaffBurstHint")}</small>
              </label>
              <label className="transport-control shaping-browser-control">
                <span className="field-label">{t("shapingOpeningPadding")}</span>
                <input
                  className="text-input mono-value shaping-opening-padding"
                  type="number"
                  inputMode="numeric"
                  min={1}
                  max={8}
                  step={1}
                  value={draft.lc_opening_padding ?? 0}
                  onChange={event => edit({ lc_opening_padding: Number(event.target.value) })}
                  disabled={busy || !browserShaping}
                />
                <small>{t("shapingOpeningPaddingHint")}</small>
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
