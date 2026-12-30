import { useCallback, useEffect, useRef, useState, type FormEvent } from "react";
import { ApiError, api } from "./api";
import { formatClock, formatNumber } from "./format";
import { IconBell, IconCheck } from "./icons";
import type { MessageKey } from "./i18n";
import type {
  Locale, NotificationStatus, NotificationUpdate, NotificationsResponse
} from "./types";

type Translate = (key: MessageKey, vars?: Record<string, string | number>) => string;
type Busy = "" | "save" | "test" | "clear" | "clear-signing";

interface NotificationsPanelProps {
  locale: Locale;
  t: Translate;
  onUnauthorized: () => void;
}

export function NotificationsPanel({ locale, t, onUnauthorized }: NotificationsPanelProps) {
  const [status, setStatus] = useState<NotificationStatus | null>(null);
  const [enabled, setEnabled] = useState(false);
  const [url, setUrl] = useState("");
  const [signingSecret, setSigningSecret] = useState("");
  const [busy, setBusy] = useState<Busy>("");
  const [notice, setNotice] = useState("");
  const [actionError, setActionError] = useState("");
  const [loadError, setLoadError] = useState("");
  const initialized = useRef(false);

  const load = useCallback(async () => {
    try {
      const next = await api.notifications();
      setStatus(next.notifications);
      if (!initialized.current) {
        initialized.current = true;
        setEnabled(next.notifications.enabled);
      }
      setLoadError("");
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) { onUnauthorized(); return; }
      if (!initialized.current) setLoadError(t("notificationsLoadFailed"));
    }
  }, [onUnauthorized, t]);

  useEffect(() => {
    void load();
    const poll = window.setInterval(() => {
      if (!document.hidden) void load();
    }, 5000);
    return () => window.clearInterval(poll);
  }, [load]);

  const typedURL = url.trim();
  const typedSigningSecret = signingSecret.trim();
  const dirty = status !== null && (enabled !== status.enabled || typedURL !== "" || typedSigningSecret !== "");

  function clearMessages() {
    setNotice("");
    setActionError("");
  }

  function editURL(value: string) {
    setUrl(value);
    clearMessages();
  }

  function editSigningSecret(value: string) {
    setSigningSecret(value);
    clearMessages();
  }

  function toggle(next: boolean) {
    setEnabled(next);
    clearMessages();
  }

  function accept(next: NotificationsResponse, message: string) {
    setStatus(next.notifications);
    setEnabled(next.notifications.enabled);
    setNotice(message);
  }

  function report(err: unknown) {
    if (err instanceof ApiError && err.status === 401) {
      onUnauthorized();
      return;
    }
    setActionError(err instanceof ApiError ? `${t("notificationsFailed")} ${err.message}` : t("networkError"));
  }

  async function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!status || busy) return;
    if (typedURL && !/^https:\/\/[^\s]+$/i.test(typedURL)) {
      setNotice("");
      setActionError(t("notificationsInvalidUrl"));
      return;
    }
    const patch: NotificationUpdate = { enabled };
    if (typedURL) patch.url = typedURL;
    if (typedSigningSecret) patch.signing_secret = typedSigningSecret;
    setBusy("save");
    clearMessages();
    try {
      const next = await api.updateNotifications(patch);
      accept(next, t("notificationsSaved"));
      setUrl("");
      setSigningSecret("");
    } catch (err) {
      report(err);
    } finally {
      setBusy("");
    }
  }

  async function test() {
    if (busy) return;
    setBusy("test");
    clearMessages();
    try {
      const next = await api.testNotification();
      accept(next, t("notificationsTestQueued"));
    } catch (err) {
      report(err);
    } finally {
      setBusy("");
    }
  }

  async function clear() {
    if (!status || busy) return;
    setBusy("clear");
    clearMessages();
    try {
      const next = await api.updateNotifications({ clear_url: true });
      accept(next, t("notificationsCleared"));
      setUrl("");
      setSigningSecret("");
    } catch (err) {
      report(err);
    } finally {
      setBusy("");
    }
  }

  async function clearSigning() {
    if (!status || busy) return;
    setBusy("clear-signing");
    clearMessages();
    try {
      const next = await api.updateNotifications({ clear_signing_secret: true });
      accept(next, t("notificationsSigningRemoved"));
      setSigningSecret("");
    } catch (err) {
      report(err);
    } finally {
      setBusy("");
    }
  }

  return (
    <section className="card notifications-card" aria-label={t("notificationsTitle")}>
      <div className="card-head notifications-head">
        <div>
          <h2 className="card-kicker notifications-kicker"><IconBell size={16} />{t("notificationsTitle")}</h2>
          <p>{t("notificationsDesc")}</p>
        </div>
        {status && (
          <span className={status.enabled ? "soft-badge notify-on" : "soft-badge notify-off"}>
            {t(status.enabled ? "notificationsDeliveryOn" : "notificationsDeliveryOff")}
          </span>
        )}
      </div>
      {!status && !loadError && <div className="notifications-loading"><span className="spinner small" />{t("loading")}</div>}
      {!status && loadError && (
        <div className="notifications-unavailable">
          <div className="inline-error" role="alert">{loadError}</div>
          <button type="button" className="btn ghost" onClick={() => void load()}>{t("retry")}</button>
        </div>
      )}
      {status && (
        <div className="notifications-grid">
          <form className="notifications-form" onSubmit={event => void save(event)}>
            <div className="notifications-enable-row">
              <button
                type="button"
                role="switch"
                aria-checked={enabled}
                aria-label={t("notificationsEnable")}
                className={enabled ? "switch on" : "switch"}
                onClick={() => toggle(!enabled)}
                disabled={busy !== ""}
              >
                <span />
              </button>
              <div>
                <strong>{t("notificationsEnable")}</strong>
                <small>{t(enabled ? "notificationsEnableHintOn" : "notificationsEnableHintOff")}</small>
              </div>
            </div>
            <label className="transport-control notifications-url">
              <span className="field-label">{t("notificationsUrl")}</span>
              <input
                className="text-input mono-value"
                type="password"
                aria-label={t("notificationsUrl")}
                value={url}
                onChange={event => editURL(event.target.value)}
                placeholder={t(status.configured ? "notificationsUrlPlaceholderConfigured" : "notificationsUrlPlaceholderNew")}
                spellCheck={false}
                autoComplete="off"
                autoCapitalize="off"
                maxLength={2048}
                disabled={busy !== ""}
              />
              <small>{t("notificationsUrlHint")}</small>
            </label>
            <label className="transport-control notifications-signing">
              <span className="field-label">{t("notificationsSigning")}</span>
              <input
                className="text-input mono-value"
                type="password"
                aria-label={t("notificationsSigning")}
                value={signingSecret}
                onChange={event => editSigningSecret(event.target.value)}
                placeholder={t(status.signature_configured ? "notificationsSigningPlaceholderConfigured" : "notificationsSigningPlaceholderNew")}
                spellCheck={false}
                autoComplete="off"
                autoCapitalize="off"
                maxLength={256}
                disabled={busy !== ""}
              />
              <small>{t("notificationsSigningHint")}</small>
            </label>
            <div className="transport-actions notifications-actions">
              <button type="submit" className="btn primary" disabled={busy !== "" || !dirty}>
                {busy === "save" && <span className="spinner small dark" />}
                {t(busy === "save" ? "notificationsSaving" : "notificationsSave")}
              </button>
              <button
                type="button"
                className="btn ghost"
                onClick={() => void test()}
                disabled={busy !== "" || !status.enabled || dirty}
              >
                {busy === "test" && <span className="spinner small" />}
                {t(busy === "test" ? "notificationsTesting" : "notificationsTest")}
              </button>
              {status.configured && (
                <button type="button" className="btn ghost notify-remove" onClick={() => void clear()} disabled={busy !== ""}>
                  {t(busy === "clear" ? "notificationsClearing" : "notificationsClear")}
                </button>
              )}
              {status.signature_configured && (
                <button type="button" className="btn ghost notify-remove" onClick={() => void clearSigning()} disabled={busy !== ""}>
                  {t(busy === "clear-signing" ? "notificationsSigningRemoving" : "notificationsSigningRemove")}
                </button>
              )}
              {dirty && busy === "" && <span className="transport-dirty">{t("notificationsUnsaved")}</span>}
            </div>
            {notice && <div className="transport-notice notifications-notice" role="status"><IconCheck size={15} /><span>{notice}</span></div>}
            {actionError && <div className="inline-error transport-error" role="alert">{actionError}</div>}
          </form>
          <aside className="notifications-side">
            <div className="field-label">{t("notificationsEndpoint")}</div>
            <div className={status.configured ? "notify-endpoint configured" : "notify-endpoint"}>
              {status.endpoint || t("notificationsNoEndpoint")}
            </div>
            <div className={status.signature_configured ? "notify-signature-state configured" : "notify-signature-state"}>
              {t(status.signature_configured ? "notificationsSignatureOn" : "notificationsSignatureOff")}
            </div>
            <div className="notifications-stats">
              <div><span>{t("notificationsDelivered")}</span><strong>{formatNumber(status.delivered, locale)}</strong></div>
              <div><span>{t("notificationsQueued")}</span><strong>{formatNumber(status.queued, locale)}</strong></div>
              <div><span>{t("notificationsFailedCount")}</span><strong className={status.failed > 0 ? "has-failures" : ""}>{formatNumber(status.failed, locale)}</strong></div>
              <div><span>{t("notificationsDropped")}</span><strong className={status.dropped > 0 ? "has-drops" : ""}>{formatNumber(status.dropped, locale)}</strong></div>
            </div>
            <dl className="notifications-times">
              <div><dt>{t("notificationsLastSuccess")}</dt><dd>{status.last_success_at ? formatClock(status.last_success_at, locale) : t("notificationsNever")}</dd></div>
              <div><dt>{t("notificationsLastAttempt")}</dt><dd>{status.last_attempt_at ? formatClock(status.last_attempt_at, locale) : t("notificationsNever")}</dd></div>
              {status.last_error && <div className="has-error"><dt>{t("notificationsLastError")}</dt><dd>{status.last_error}</dd></div>}
            </dl>
            <p className="transport-note">{t("notificationsNote")}</p>
          </aside>
        </div>
      )}
    </section>
  );
}
