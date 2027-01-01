import { useCallback, useEffect, useState } from "react";
import type { Locale, AuditHistory, AuthAuditHistory } from "./types";
import type { T } from "./Dashboard";
import type { MessageKey } from "./i18n";
import { ApiError, api } from "./api";
import { formatNumber, shortId } from "./format";
import { IconHistory, IconRefresh, IconEye, IconShield } from "./icons";

interface Props {
  locale: Locale;
  t: T;
  onUnauthorized: () => void;
}

const ACTION_LABELS: Record<string, MessageKey> = {
  "client.create": "auditActionClientCreate",
  "client.update": "auditActionClientUpdate",
  "client.delete": "auditActionClientDelete",
  "client.rotate": "auditActionClientRotate",
  "client.reset_traffic": "auditActionClientResetTraffic",
  "transport.update": "auditActionTransportUpdate",
  "notifications.update": "auditActionNotificationsUpdate",
  "notifications.test": "auditActionNotificationsTest",
  "operator.create": "auditActionOperatorCreate",
  "operator.update": "auditActionOperatorUpdate",
  "operator.delete": "auditActionOperatorDelete",
  "operator.totp_begin": "auditActionOperatorTOTPBegin",
  "operator.totp_confirm": "auditActionOperatorTOTPConfirm",
  "operator.totp_recovery_regenerate": "auditActionOperatorTOTPRecoveryRegenerate",
  "operator.totp_disable": "auditActionOperatorTOTPDisable"
};

function formatAuditTime(value: string, locale: Locale): string {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return "—";
  return new Intl.DateTimeFormat(locale === "zh" ? "zh-CN" : "en-US", {
    year: "numeric", month: "short", day: "numeric",
    hour: "2-digit", minute: "2-digit", second: "2-digit", hourCycle: "h23"
  }).format(date);
}

export function AuditPage({ locale, t, onUnauthorized }: Props) {
  const [history, setHistory] = useState<AuditHistory | null>(null);
  const [signIns, setSignIns] = useState<AuthAuditHistory | null>(null);
  const [error, setError] = useState("");
  const [spinning, setSpinning] = useState(false);

  const load = useCallback(async (manual = false) => {
    if (manual) setSpinning(true);
    try {
      // Both views are administrator-only. Sign-in outcomes live in their own
      // bounded ring and never appear among successful mutations.
      const [next, nextSignIns] = await Promise.all([api.audit(), api.authAudit()]);
      setHistory(next);
      setSignIns(nextSignIns);
      setError("");
    } catch (err) {
      if (err instanceof ApiError && (err.status === 401 || err.status === 403)) { onUnauthorized(); return; }
      setError(err instanceof TypeError ? t("networkError") : t("auditLoadFailed"));
    } finally {
      if (manual) setSpinning(false);
    }
  }, [onUnauthorized, t]);

  useEffect(() => {
    void load();
    const timer = window.setInterval(() => { if (!document.hidden) void load(); }, 15000);
    return () => window.clearInterval(timer);
  }, [load]);

  const events = history?.events ?? [];
  return (
    <div className="page-enter audit-page">
      <section className="page-head">
        <div>
          <div className="eyebrow"><span className="pulse-dot" />{t("auditEyebrow")}</div>
          <h1>{t("auditTitle")}</h1>
          <p>{t("auditDesc")}</p>
        </div>
        <div className="head-actions">
          <button type="button" className="btn ghost icon-only" onClick={() => void load(true)} aria-label={t("refresh")} title={t("refresh")}><IconRefresh size={18} className={spinning ? "spin" : ""} /></button>
        </div>
      </section>
      <section className="card audit-guide">
        <span className="audit-guide-icon"><IconHistory size={19} /></span>
        <div><h2>{t("auditGuideTitle")}</h2><p>{t("auditGuideDesc")}</p></div>
      </section>
      {error && <div className="inline-error" role="alert">{error}</div>}
      {!history && !error && <div className="client-skeleton">{[0, 1, 2].map(i => <div key={i} className="skeleton-row"><span /><span /><span /></div>)}</div>}
      {history && signIns && (
        <>
          <section className="audit-summary" aria-label={t("auditOverviewLabel")}>
            <article className="audit-stat" data-audit-stat="total">
              <span>{t("auditTotalLabel")}</span><strong>{formatNumber(history.total_recorded, locale)}</strong><small>{t("auditTotalHint")}</small>
            </article>
            <article className="audit-stat" data-audit-stat="retained">
              <span>{t("auditRetainedLabel")}</span><strong>{formatNumber(events.length, locale)}</strong><small>{t("auditRetainedHint")}</small>
            </article>
            <article className="audit-stat" data-audit-stat="capacity">
              <span>{t("auditCapacityLabel")}</span><strong>{formatNumber(history.capacity, locale)}</strong><small>{t("auditCapacityHint")}</small>
            </article>
          </section>
          {events.length === 0
            ? <div className="empty-state compact"><div className="empty-art"><IconHistory size={34} /></div><h3>{t("auditEmptyTitle")}</h3><p>{t("auditEmptyDesc")}</p></div>
            : <div className="table-card audit-table-wrap">
              <table className="client-table operator-table audit-table" aria-label={t("auditTableLabel")}>
                <thead><tr><th>{t("auditColSequence")}</th><th>{t("auditColTime")}</th><th>{t("auditColActor")}</th><th>{t("auditColAction")}</th><th>{t("auditColRequest")}</th></tr></thead>
                <tbody>
                  {events.map(event => (
                    <tr key={event.sequence} data-audit-sequence={event.sequence}>
                      <td data-label={t("auditColSequence")}><span className="audit-sequence">#{formatNumber(event.sequence, locale)}</span></td>
                      <td data-label={t("auditColTime")}><time className="audit-time" dateTime={event.timestamp} title={event.timestamp}>{formatAuditTime(event.timestamp, locale)}</time></td>
                      <td data-label={t("auditColActor")}>
                        <div className="audit-actor">
                          <div className="identity-cell">
                            <div className="client-avatar audit-avatar">{event.actor.trim().slice(0, 1).toUpperCase() || "?"}</div>
                            <div className="identity-text"><strong>{event.actor}</strong><span title={event.operator}>{event.operator ? shortId(event.operator) : t("auditBuiltIn")}</span></div>
                          </div>
                          <span className={`operator-role ${event.role === "viewer" ? "viewer" : "admin"}`}>{event.role === "viewer" ? <IconEye size={12} /> : <IconShield size={12} />}{t(event.role === "viewer" ? "operatorsRoleViewer" : "operatorsRoleAdmin")}</span>
                        </div>
                      </td>
                      <td data-label={t("auditColAction")}>
                        <div className="audit-action"><strong>{ACTION_LABELS[event.action] ? t(ACTION_LABELS[event.action]) : event.action}</strong><code>{event.action}</code></div>
                      </td>
                      <td data-label={t("auditColRequest")}>
                        <div className="audit-request">
                          <div className="audit-request-head"><span className="audit-method" data-method={event.method}>{event.method}</span><span className="audit-status">{event.status}</span></div>
                          <code className="audit-path" title={event.path}>{event.path}</code>
                        </div>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>}
          <p className="audit-order-note"><IconHistory size={13} />{t("auditOrderNote")}</p>
          <p className="audit-caveat"><IconShield size={15} /><span>{t("auditCaveat")}</span></p>
          <section className="auth-audit-section" data-auth-audit-section="sign-ins" aria-label={t("authAuditTitle")}>
            <div className="card auth-audit-guide">
              <span className="auth-audit-guide-icon"><IconHistory size={19} /></span>
              <div><h2>{t("authAuditTitle")}</h2><p>{t("authAuditDesc")}</p></div>
            </div>
            <section className="auth-audit-summary" aria-label={t("authAuditOverviewLabel")}>
              <article className="auth-audit-stat" data-auth-audit-stat="total">
                <span>{t("authAuditTotalLabel")}</span><strong>{formatNumber(signIns.total_recorded, locale)}</strong><small>{t("authAuditTotalHint")}</small>
              </article>
              <article className="auth-audit-stat" data-auth-audit-stat="retained">
                <span>{t("authAuditRetainedLabel")}</span><strong>{formatNumber(signIns.events.length, locale)}</strong><small>{t("authAuditRetainedHint")}</small>
              </article>
              <article className="auth-audit-stat" data-auth-audit-stat="capacity">
                <span>{t("authAuditCapacityLabel")}</span><strong>{formatNumber(signIns.capacity, locale)}</strong><small>{t("authAuditCapacityHint")}</small>
              </article>
            </section>
            {signIns.events.length === 0
              ? <div className="empty-state compact" data-auth-audit-empty><div className="empty-art"><IconHistory size={34} /></div><h3>{t("authAuditEmptyTitle")}</h3><p>{t("authAuditEmptyDesc")}</p></div>
              : <div className="table-card auth-audit-table-wrap">
                <table className="client-table operator-table auth-audit-table" aria-label={t("authAuditTableLabel")}>
                  <thead><tr><th>{t("authAuditColSequence")}</th><th>{t("authAuditColTime")}</th><th>{t("authAuditColOutcome")}</th><th>{t("authAuditColAccount")}</th><th>{t("authAuditColRole")}</th><th>{t("authAuditColRequest")}</th></tr></thead>
                  <tbody>
                    {signIns.events.map(event => (
                      <tr key={event.sequence} data-auth-audit-sequence={event.sequence} data-auth-audit-outcome={event.outcome}>
                        <td data-label={t("authAuditColSequence")}><span className="audit-sequence">#{formatNumber(event.sequence, locale)}</span></td>
                        <td data-label={t("authAuditColTime")}><time className="audit-time" dateTime={event.timestamp} title={event.timestamp}>{formatAuditTime(event.timestamp, locale)}</time></td>
                        <td data-label={t("authAuditColOutcome")}>
                          <div className="auth-audit-outcome-cell">
                            <span className={`auth-audit-outcome ${event.outcome}`}>{t(event.outcome === "success" ? "authAuditOutcomeSuccess" : "authAuditOutcomeFailure")}</span>
                            <code>{event.outcome}</code>
                          </div>
                        </td>
                        <td data-label={t("authAuditColAccount")}>
                          <div className="auth-audit-account">
                            <div className="client-avatar auth-audit-avatar">{event.name.trim().slice(0, 1).toUpperCase() || "?"}</div>
                            <div className="auth-audit-account-text">
                              <strong>{event.name}</strong>
                              {event.operator && <span title={event.operator}>{shortId(event.operator)}</span>}
                            </div>
                          </div>
                        </td>
                        <td data-label={t("authAuditColRole")}>
                          {event.role
                            ? <span className={`operator-role auth-audit-role ${event.role === "viewer" ? "viewer" : "admin"}`}>{event.role === "viewer" ? <IconEye size={12} /> : <IconShield size={12} />}{t(event.role === "viewer" ? "operatorsRoleViewer" : "operatorsRoleAdmin")}</span>
                            : <span className="auth-audit-role none">—</span>}
                        </td>
                        <td data-label={t("authAuditColRequest")}>
                          <div className="audit-request auth-audit-request">
                            <div className="audit-request-head"><span className="audit-method" data-method={event.method}>{event.method}</span><span className="audit-status auth-audit-status" data-outcome={event.outcome}>{event.status}</span></div>
                            <code className="audit-path" title={event.path}>{event.path}</code>
                          </div>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>}
            <p className="auth-audit-order-note"><IconHistory size={13} />{t("authAuditOrderNote")}</p>
            <p className="auth-audit-caveat"><IconShield size={15} /><span>{t("authAuditCaveat")}</span></p>
          </section>
        </>
      )}
    </div>
  );
}
