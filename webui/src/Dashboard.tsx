import { useCallback, useEffect, useState, type ReactNode } from "react";
import type { Locale, Overview as OverviewData, Principal } from "./types";
import type { MessageKey } from "./i18n";
import { ApiError, api } from "./api";
import { formatBytes, formatClock, formatDuration, formatNumber, middleTruncate } from "./format";
import { LanguageButton } from "./Auth";
import {
  IconArrow, IconBook, IconCheck, IconCopy, IconDownload, IconGlobe, IconHistory, IconLogout, IconOverview, IconPulse,
  IconRefresh, IconServer, IconShield, IconUpload, IconUsers, LogoMark
} from "./icons";
import { ClientsPage } from "./Clients";
import { AuditPage } from "./Audit";
import { NotificationsPanel } from "./NotificationsPanel";
import { OperatorsPage } from "./Operators";
import { MODE_LABELS, TransportPanel } from "./TransportPanel";

export type T = (key: MessageKey, vars?: Record<string, string | number>) => string;
type View = "overview" | "clients" | "operators" | "audit" | "guide";

interface ShellProps {
  locale: Locale;
  t: T;
  principal: Principal;
  onToggleLocale: () => void;
  onLogout: () => void;
}

async function writeClipboard(text: string): Promise<void> {
  if (navigator.clipboard?.writeText) {
    await navigator.clipboard.writeText(text);
    return;
  }
  const area = document.createElement("textarea");
  area.value = text;
  area.style.position = "fixed";
  area.style.opacity = "0";
  document.body.appendChild(area);
  area.select();
  document.execCommand("copy");
  area.remove();
}

export function Dashboard({ locale, t, principal, onToggleLocale, onLogout }: ShellProps) {
  const [view, setView] = useState<View>("overview");
  const [navOpen, setNavOpen] = useState(false);
  const expire = useCallback(() => onLogout(), [onLogout]);
  const canAdmin = principal.role === "admin";

  const nav: { id: View; label: MessageKey; icon: typeof IconOverview }[] = [
    { id: "overview", label: "navOverview", icon: IconOverview },
    { id: "clients", label: "navClients", icon: IconUsers },
    ...(canAdmin ? [
      { id: "operators" as View, label: "navOperators" as MessageKey, icon: IconShield },
      { id: "audit" as View, label: "navAudit" as MessageKey, icon: IconHistory }
    ] : []),
    { id: "guide", label: "navGuide", icon: IconBook }
  ];
  function go(next: View) { setView(next); setNavOpen(false); }

  return (
    <div className="app-shell">
      <aside className={navOpen ? "sidebar open" : "sidebar"}>
        <div className="side-brand">
          <LogoMark size={36} />
          <div><div className="brand-word">lc<span>relay</span></div><div className="brand-sub">{t("relayMode")}</div></div>
        </div>
        <div className="side-label">{t("navWorkspace")}</div>
        <nav className="side-nav" aria-label="Primary">
          {nav.map(item => {
            const Icon = item.icon;
            return <button key={item.id} type="button" onClick={() => go(item.id)} className={view === item.id ? "nav-item active" : "nav-item"} aria-current={view === item.id ? "page" : undefined}>
              <Icon size={19} /><span>{t(item.label)}</span>{view === item.id && <span className="nav-notchr" />}
            </button>;
          })}
        </nav>
        <div className="side-spacer" />
        <div className="side-node">
          <div className="side-node-head"><span className="pulse-dot" /><span>{t("relayMode")}</span></div>
          <div className="side-node-meta">LC-1 <span>·</span> TLS 1.3</div>
        </div>
        <div className="side-foot">
          <div className="admin-chip"><div className="admin-avatar">{(canAdmin ? "A" : principal.name.trim().slice(0, 1).toUpperCase() || "V")}</div><div><strong>{t(canAdmin ? "footerRole" : "viewerRole")}</strong><small>{canAdmin && principal.name === "Primary administrator" ? "root@lc-relay" : principal.name}</small></div></div>
          <button type="button" className="icon-btn side-logout" onClick={onLogout} aria-label={t("signOut")} title={t("signOut")}><IconLogout size={19} /></button>
        </div>
      </aside>
      {navOpen && <button type="button" className="nav-scrim" aria-label="Close menu" onClick={() => setNavOpen(false)} />}
      <div className="app-main">
        <header className="topbar">
          <button type="button" className="icon-btn menu-btn" aria-label="Open menu" onClick={() => setNavOpen(true)}>
            <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round"><path d="M4 7h16M4 12h16M4 17h10" /></svg>
          </button>
          <div className="top-crumb"><span className="top-root">LC RELAY</span><span>/</span><span>{t(view === "overview" ? "navOverview" : view === "clients" ? "navClients" : view === "operators" ? "navOperators" : view === "audit" ? "navAudit" : "navGuide")}</span></div>
          <div className="top-actions">
            <span className="live-tag"><span className="pulse-dot" />{t("live")}</span>
            <LanguageButton locale={locale} onClick={onToggleLocale} />
          </div>
        </header>
        <div className="content">
          {view === "overview" && <Overview locale={locale} t={t} readOnly={!canAdmin} onUnauthorized={expire} onManage={() => go("clients")} />}
          {view === "clients" && <ClientsPage locale={locale} t={t} readOnly={!canAdmin} onUnauthorized={expire} />}
          {view === "operators" && canAdmin && <OperatorsPage locale={locale} t={t} principalName={principal.name} onUnauthorized={expire} />}
          {view === "audit" && canAdmin && <AuditPage locale={locale} t={t} onUnauthorized={expire} />}
          {view === "guide" && <Guide t={t} onBack={() => go("overview")} />}
          <footer className="page-foot"><span>{t("footNote")}</span><span>LC-1 / {new Date().getFullYear()}</span></footer>
        </div>
      </div>
    </div>
  );
}

interface OverviewProps {
  locale: Locale;
  t: T;
  readOnly: boolean;
  onUnauthorized: () => void;
  onManage: () => void;
}

function Overview({ locale, t, readOnly, onUnauthorized, onManage }: OverviewProps) {
  const [data, setData] = useState<OverviewData | null>(null);
  const [error, setError] = useState("");
  const [spinning, setSpinning] = useState(false);
  const [now, setNow] = useState(Date.now());

  const load = useCallback(async (manual = false) => {
    if (manual) setSpinning(true);
    try {
      const next = await api.overview();
      setData(next);
      setError("");
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) { onUnauthorized(); return; }
      if (!manual) setError(err instanceof TypeError ? t("networkError") : t("errorGeneric"));
    } finally {
      if (manual) setSpinning(false);
    }
  }, [onUnauthorized, t]);

  useEffect(() => {
    void load();
    const poll = window.setInterval(() => {
      if (!document.hidden) void load();
    }, 8000);
    const tick = window.setInterval(() => setNow(Date.now()), 1000);
    return () => { window.clearInterval(poll); window.clearInterval(tick); };
  }, [load]);

  if (!data) {
    return <div className="page-enter"><div className="loading-panel"><span className="spinner" />{t("loading")}</div></div>;
  }
  const uptime = data.uptime_seconds + Math.max(0, Math.floor((now - Date.parse(data.started_at) - data.uptime_seconds * 1000) / 1000));
  return (
    <div className="page-enter">
      <section className="page-head">
        <div>
          <div className="eyebrow"><span className="pulse-dot" />{t("overviewEyebrow")}</div>
          <h1>{t("overviewTitle")}</h1>
          <p>{t("overviewDesc")}</p>
        </div>
        <div className="head-actions">
          <span className="online-pill"><span className="status-dot online" />{t("relayOnline")}</span>
          <button type="button" className="btn ghost icon-only" onClick={() => void load(true)} aria-label={t("refresh")} title={t("refresh")}><IconRefresh size={18} className={spinning ? "spin" : ""} /></button>
        </div>
      </section>
      {error && <div className="inline-error" role="alert">{error}</div>}
      <section className="metric-grid">
        <MetricCard tone="mint" icon={<IconPulse size={20} />} label={t("activeSessions")} value={formatNumber(data.traffic.online, locale)} foot={`${formatNumber(data.clients_enabled, locale)} ${t("enabledClients").toLowerCase()} · ${t("ofEnrolled", { total: data.clients_total })}`} />
        <MetricCard tone="sky" icon={<IconUsers size={20} />} label={t("enabledClients")} value={formatNumber(data.clients_enabled, locale)} foot={t("ofEnrolled", { total: data.clients_total })} />
        <MetricCard tone="violet" icon={<IconArrow size={20} />} label={t("delivered")} value={formatBytes(data.traffic.tx_bytes, locale)} foot={t("sinceRestart")} />
        <MetricCard tone="amber" icon={<IconArrow size={20} className="flip-x" />} label={t("received")} value={formatBytes(data.traffic.rx_bytes, locale)} foot={t("sinceRestart")} />
      </section>
      <section className="card traffic-ledger" aria-label={t("trafficLedgerTitle")}>
        <div className="card-head">
          <div>
            <div className="card-kicker"><IconPulse size={16} />{t("trafficLedgerTitle")}</div>
            <p>{t("trafficPayloadHint")}</p>
          </div>
          <span className="soft-badge">{t("trafficLedgerBadge")}</span>
        </div>
        <div className="ledger-grid">
          <LedgerDirection
            tone="mint" icon={<IconDownload size={19} />} title={t("trafficToClients")}
            payload={data.traffic.payload_tx_bytes ?? 0} overhead={data.traffic.overhead_tx_bytes ?? 0}
            record={data.traffic.tx_bytes} locale={locale} t={t}
          />
          <LedgerDirection
            tone="sky" icon={<IconUpload size={19} />} title={t("trafficFromClients")}
            payload={data.traffic.payload_rx_bytes ?? 0} overhead={data.traffic.overhead_rx_bytes ?? 0}
            record={data.traffic.rx_bytes} locale={locale} t={t}
          />
        </div>
        <div className="ledger-notes">
          <p><IconShield size={15} /><span>{t("trafficOverheadHint")} {t("trafficOuterHint")}</span></p>
        </div>
        <p className="ledger-window">{t("trafficWindowNote", { time: formatClock(data.started_at, locale) })}</p>
      </section>
      {readOnly && <div className="viewer-scope" role="note"><IconShield size={18} /><div><strong>{t("viewerNoticeTitle")}</strong><p>{t("viewerNoticeDesc")}</p></div></div>}
      <div className={readOnly ? "overview-grid viewer" : "overview-grid"}>
        {!readOnly && <section className="card endpoint-card">
          <div className="card-head">
            <div><div className="card-kicker"><IconGlobe size={16} />{t("endpointTitle")}</div><p>{t("endpointDesc")}</p></div>
            <span className="soft-badge">{MODE_LABELS[data.transport.mode]} / TLS 1.3</span>
          </div>
          <div className="endpoint-list">
            <CopyRow label={t("publicHost")} value={data.host} t={t} />
            <CopyRow label={t("relayListen")} value={data.listen} mono t={t} />
            <CopyRow label={t("streamPath")} value={data.stream_path} mono t={t} secret />
            <CopyRow label={t("serverIdentity")} value={data.server_public_key} mono t={t} compact />
            <CopyRow label={t("certFingerprint")} value={data.certificate_fingerprint} mono t={t} compact />
          </div>
          <p className="card-note"><IconShield size={15} /><span>{t("endpointNote")}</span></p>
        </section>}
        <div className="overview-rail">
          <section className="card fabric-card">
            <div className="fabric-graphic" aria-hidden="true"><div className="beam beam-a" /><div className="beam beam-b" /><div className="fabric-core"><LogoMark size={42} /></div></div>
            <h3>{t("fabricTitle")}</h3>
            <p>{t("fabricDesc")}</p>
            <ul className="check-list">
              <li><span><IconCheck size={13} /></span>{t("fabricPoint1")}</li>
              <li><span><IconCheck size={13} /></span>{t("fabricPoint2")}</li>
              <li><span><IconCheck size={13} /></span>{t("fabricPoint3")}</li>
            </ul>
          </section>
          {!readOnly && <section className="card quick-card">
            <div className="card-kicker"><IconServer size={16} />{t("quickTitle")}</div>
            <p>{t("quickDesc")}</p>
            <ol className="quick-steps">
              <li><b>01</b><span>{t("quickStep1")}</span></li>
              <li><b>02</b><span>{t("quickStep2")}</span></li>
              <li><b>03</b><span>{t("quickStep3")}</span></li>
            </ol>
            <button type="button" className="btn secondary full" onClick={onManage}>{t("quickAction")}<IconArrow size={16} /></button>
          </section>}
        </div>
      </div>
      {!readOnly && <TransportPanel
        locale={locale}
        transport={data.transport}
        usage={data.transport_usage ?? []}
        t={t}
        onUpdated={next => setData(current => current ? {
          ...current,
          transport: next.transport,
          stream_path: next.transport.path,
          transport_usage: next.transport_usage
        } : current)}
        onUnauthorized={onUnauthorized}
      />}
      {!readOnly && <NotificationsPanel locale={locale} t={t} onUnauthorized={onUnauthorized} />}
      <section className="runtime-strip">
        <div><span>{t("runtimeTitle")}</span><strong>{formatDuration(uptime, locale)}</strong><small>{t("runtimeUptime")}</small></div>
        <div><span>PROFILE</span><strong>{data.profile === "rootless" ? t("profileRootless") : t("profileRoot")}</strong><small>{t("runtimeProfile")}</small></div>
        <div><span>VERSION</span><strong>{data.version}</strong><small>{t("runtimeVersion")}</small></div>
        <div><span>COMMIT</span><strong className="mono-value">{data.commit ? data.commit.slice(0, 12) : "—"}</strong><small>{t("runtimeCommit")}</small></div>
        <div><span>SESSION START</span><strong>{formatClock(data.started_at, locale)}</strong><small>{t("runtimeUptime")}</small></div>
      </section>
    </div>
  );
}

function MetricCard({ tone, icon, label, value, foot }: { tone: string; icon: ReactNode; label: string; value: string; foot: string }) {
  return (
    <article className={`metric-card tone-${tone}`}>
      <div className="metric-top"><span className="metric-icon">{icon}</span><span>{label}</span></div>
      <div className="metric-value">{value}</div>
      <div className="metric-foot">{foot}</div>
    </article>
  );
}

function LedgerDirection({ tone, icon, title, payload, overhead, record, locale, t }: {
  tone: string; icon: ReactNode; title: string; payload: number; overhead: number; record: number; locale: Locale; t: T;
}) {
  const payloadShare = record > 0 ? Math.min(100, Math.max(0, payload / record * 100)) : 0;
  return (
    <article className={`ledger-direction tone-${tone}`}>
      <div className="ledger-direction-head"><span className="ledger-icon">{icon}</span><h3>{title}</h3></div>
      <div className="ledger-primary">
        <span>{t("trafficPayload")}</span>
        <strong>{formatBytes(payload, locale)}</strong>
        <small>{`${payloadShare.toFixed(payloadShare > 0 && payloadShare < 1 ? 2 : 1)}% ${t("trafficRecord").toLowerCase()}`}</small>
      </div>
      <div className="ledger-meter" aria-hidden="true"><span style={{ width: `${payloadShare}%` }} /></div>
      <dl className="ledger-breakdown">
        <div><dt title={t("trafficOverheadHint")}>{t("trafficOverhead")}</dt><dd>{formatBytes(overhead, locale)}</dd></div>
        <div><dt>{t("trafficRecord")}</dt><dd>{formatBytes(record, locale)}</dd></div>
      </dl>
    </article>
  );
}

function CopyRow({ label, value, t, mono, compact, secret }: { label: string; value: string; t: T; mono?: boolean; compact?: boolean; secret?: boolean }) {
  const [copied, setCopied] = useState(false);
  async function copy() {
    try { await writeClipboard(value); setCopied(true); window.setTimeout(() => setCopied(false), 1400); } catch { /* selection remains available */ }
  }
  const shown = compact ? middleTruncate(value, 28, 10) : secret ? middleTruncate(value, 14, 6) : value;
  return (
    <div className="copy-row">
      <div className="copy-label">{label}</div>
      <div className={mono ? "copy-value mono" : "copy-value"} title={compact || secret ? value : undefined}>{value && <span>{shown}</span>}</div>
      <button type="button" className={copied ? "copy-btn copied" : "copy-btn"} onClick={() => void copy()} aria-label={`${t("copy")} ${label}`}>
        {copied ? <IconCheck size={15} /> : <IconCopy size={15} />}<span>{t(copied ? "copied" : "copy")}</span>
      </button>
    </div>
  );
}

function Guide({ t, onBack }: { t: T; onBack: () => void }) {
  const [copied, setCopied] = useState(false);
  const command = "lc client --config client.json";
  async function copy() { try { await writeClipboard(command); setCopied(true); window.setTimeout(() => setCopied(false), 1500); } catch { /* ignore */ } }
  return (
    <div className="page-enter guide-page">
      <section className="page-head"><div><div className="eyebrow"><span className="pulse-dot" />{t("guideEyebrow")}</div><h1>{t("guideTitle")}</h1><p>{t("guideDesc")}</p></div></section>
      <div className="guide-grid">
        <div className="guide-steps">
          <article className="guide-card"><span className="step-num">01</span><div className="guide-icon"><IconUsers size={21} /></div><h3>{t("guideStep1Title")}</h3><p>{t("guideStep1Desc")}</p></article>
          <article className="guide-card"><span className="step-num">02</span><div className="guide-icon"><IconServer size={21} /></div><h3>{t("guideStep2Title")}</h3><p>{t("guideStep2Desc")}</p>
            <div className="command-box"><code><span className="prompt">$</span> {command}</code><button type="button" onClick={() => void copy()} aria-label={t("guideCopy")}>{copied ? <IconCheck size={16} /> : <IconCopy size={16} />}</button></div>
          </article>
          <article className="guide-card"><span className="step-num">03</span><div className="guide-icon"><IconGlobe size={21} /></div><h3>{t("guideStep3Title")}</h3><p>{t("guideStep3Desc")}</p><div className="socks-chip"><span>SOCKS5</span><code>127.0.0.1:1080</code></div></article>
        </div>
        <aside className="guide-aside">
          <section className="card"><div className="card-kicker"><IconShield size={16} />{t("bundleContents")}</div>
            <div className="file-row"><code>client.json</code><p>{t("bundleClientJson")}</p></div>
            <div className="file-row"><code>client.key</code><p>{t("bundleClientKey")}</p></div>
            <div className="file-row"><code>ca.pem</code><p>{t("bundleCa")}</p></div>
          </section>
          <section className="card notes-card"><div className="card-kicker"><IconCheck size={16} />{t("securityTitle")}</div><ul><li>{t("security1")}</li><li>{t("security2")}</li><li>{t("security3")}</li></ul></section>
          <button type="button" className="btn ghost" onClick={onBack}>{t("backOverview")}</button>
        </aside>
      </div>
    </div>
  );
}
