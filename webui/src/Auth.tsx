import { useState, type FormEvent } from "react";
import type { Locale } from "./types";
import type { MessageKey } from "./i18n";
import { ApiError } from "./api";
import { IconArrow, IconCheck, IconEye, IconEyeOff, IconKey, IconLock, IconShield, IconUsers, LogoMark } from "./icons";

type T = (key: MessageKey, vars?: Record<string, string | number>) => string;

interface Props {
  mode: "setup" | "login";
  locale: Locale;
  t: T;
  onToggleLocale: () => void;
  onSetup: (password: string) => Promise<void>;
  onLogin: (username: string, password: string, totp: string, recoveryCode: string) => Promise<void>;
}

export function LanguageButton({ locale, onClick }: { locale: Locale; onClick: () => void }) {
  return (
    <button type="button" className="lang-switch" onClick={onClick} aria-label="Change language">
      <span className={locale === "zh" ? "lang-dot" : "lang-dot dim"} />
      {locale === "zh" ? "中文" : "EN"}
    </button>
  );
}

export function AuthScreen({ mode, locale, t, onToggleLocale, onSetup, onLogin }: Props) {
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [totp, setTotp] = useState("");
  const [recoveryMode, setRecoveryMode] = useState(false);
  const [recoveryCode, setRecoveryCode] = useState("");
  const [confirm, setConfirm] = useState("");
  const [visible, setVisible] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const isSetup = mode === "setup";

  async function submit(event: FormEvent) {
    event.preventDefault();
    setError("");
    if (isSetup) {
      if ([...password].length < 10) { setError(t("tooShort")); return; }
      if (password !== confirm) { setError(t("mismatch")); return; }
    } else if (username.trim() !== "" && recoveryMode && recoveryCode.trim() === "") {
      setError(t("recoveryRequired"));
      return;
    }
    setBusy(true);
    try {
      if (isSetup) await onSetup(password);
      else await onLogin(username.trim(), password, recoveryMode ? "" : totp.trim(), recoveryMode ? recoveryCode.trim() : "");
    } catch (err) {
      if (!isSetup && err instanceof ApiError && err.status === 429) {
        setError(t("loginThrottled"));
      } else if (!isSetup && err instanceof ApiError && err.code === "totp_required") {
        setError(t(recoveryMode ? "recoveryRequired" : "totpRequired"));
      } else if (!isSetup && err instanceof ApiError && err.code === "invalid_totp") {
        setError(t("totpInvalid"));
      } else if (!isSetup && err instanceof ApiError && err.code === "invalid_recovery_code") {
        setError(t("recoveryInvalid"));
      } else {
        setError(t(isSetup ? "setupFailed" : "loginFailed"));
      }
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="auth-page">
      <div className="auth-ambient ambient-one" />
      <div className="auth-ambient ambient-two" />
      <div className="auth-topbar">
        <div className="brand-lockup"><LogoMark size={38} /><div><div className="brand-word">lc<span>relay</span></div><div className="brand-sub">{t("tagline")}</div></div></div>
        <LanguageButton locale={locale} onClick={onToggleLocale} />
      </div>
      <main className="auth-main">
        <section className="auth-story">
          <div className="story-grid" />
          <div className="eyebrow light"><span className="pulse-dot" />{isSetup ? "NEW RELAY NODE" : "SECURE SESSION"}</div>
          <h1>{t("setupNoteTitle")}</h1>
          <p className="story-lead">{isSetup ? (locale === "zh" ? "LC Relay 把身份、证书与会话封装在一条安静的 TLS 通道里。" : "LC Relay folds identity, certificates and sessions into one quiet TLS channel.") : (locale === "zh" ? "控制平面已锁定。只有持有管理员口令的人可以继续。" : "The control plane is sealed. Only the holder of the administrator passphrase may continue.")}</p>
          <div className="story-points">
            <div><span><IconCheck size={14} /></span>{t("setupNote1")}</div>
            <div><span><IconCheck size={14} /></span>{t("setupNote2")}</div>
            <div><span><IconCheck size={14} /></span>{t("setupNote3")}</div>
          </div>
          <div className="story-orbit" aria-hidden="true">
            <div className="orbit-ring ring-a" /><div className="orbit-ring ring-b" /><div className="orbit-ring ring-c" />
            <div className="orbit-core"><LogoMark size={68} /></div>
            <div className="orbit-chip chip-a"><IconShield size={14} /> TLS 1.3</div>
            <div className="orbit-chip chip-b"><IconLock size={14} /> Ed25519</div>
          </div>
        </section>
        <section className="auth-panel">
          <div className="auth-form">
            <div className="eyebrow">{t(isSetup ? "setupEyebrow" : "loginEyebrow")}</div>
            <h2>{t(isSetup ? "setupTitle" : "loginTitle")}</h2>
            <p className="auth-desc">{t(isSetup ? "setupDesc" : "loginDesc")}</p>
            <form onSubmit={submit} noValidate>
              {!isSetup && <>
                <label htmlFor="operator-username">{t("username")}</label>
                <div className="input-wrap">
                  <IconUsers size={18} />
                  <input id="operator-username" name="username" autoComplete="username" autoFocus
                    type="text" value={username} onChange={(e) => setUsername(e.target.value)}
                    placeholder={t("usernamePlaceholder")} maxLength={64} spellCheck={false} disabled={busy} />
                </div>
                <p className="input-hint">{t("usernameHint")}</p>
                {username.trim() !== "" && <>
                  {!recoveryMode ? <>
                    <label htmlFor="operator-totp">{t("totpCode")}</label>
                    <div className="input-wrap">
                      <IconShield size={18} />
                      <input id="operator-totp" name="totp" autoComplete="one-time-code" inputMode="numeric"
                        type="text" value={totp} onChange={(e) => { setTotp(e.target.value); if (error) setError(""); }}
                        placeholder={t("totpPlaceholder")} maxLength={7} spellCheck={false} disabled={busy} />
                    </div>
                    <p className="input-hint">{t("totpHint")}</p>
                    <button type="button" className="auth-mode-toggle" onClick={() => { setRecoveryMode(true); setTotp(""); setError(""); }} disabled={busy}>{t("recoveryUse")}</button>
                  </> : <>
                    <label htmlFor="operator-recovery-code">{t("recoveryCode")}</label>
                    <div className="input-wrap">
                      <IconKey size={18} />
                      <input id="operator-recovery-code" name="recovery_code" autoComplete="off" autoFocus
                        type="text" value={recoveryCode} onChange={(e) => { setRecoveryCode(e.target.value); if (error) setError(""); }}
                        placeholder={t("recoveryPlaceholder")} maxLength={16} spellCheck={false} disabled={busy} />
                    </div>
                    <p className="input-hint">{t("recoveryHint")}</p>
                    <button type="button" className="auth-mode-toggle" onClick={() => { setRecoveryMode(false); setRecoveryCode(""); setError(""); }} disabled={busy}>{t("recoveryUseTotp")}</button>
                  </>}
                </>}
              </>}
              <label htmlFor="admin-password">{t("password")}</label>
              <div className="input-wrap">
                <IconLock size={18} />
                <input id="admin-password" name="password" autoComplete={isSetup ? "new-password" : "current-password"} autoFocus={isSetup}
                  type={visible ? "text" : "password"} value={password} onChange={(e) => setPassword(e.target.value)}
                  placeholder={t("passwordPlaceholder")} maxLength={128} disabled={busy} />
                <button type="button" className="input-action" onClick={() => setVisible(v => !v)} aria-label={t(visible ? "hidePassword" : "showPassword")}>
                  {visible ? <IconEyeOff size={18} /> : <IconEye size={18} />}
                </button>
              </div>
              {isSetup && <>
                <label htmlFor="confirm-password">{t("confirmPassword")}</label>
                <div className="input-wrap">
                  <IconLock size={18} />
                  <input id="confirm-password" name="confirm-password" autoComplete="new-password" type={visible ? "text" : "password"}
                    value={confirm} onChange={(e) => setConfirm(e.target.value)} placeholder={t("confirmPlaceholder")} maxLength={128} disabled={busy} />
                </div>
                <p className="input-hint">{t("passwordHint")}</p>
              </>}
              {error && <div className="form-error" role="alert">{error}</div>}
              <button className="btn primary auth-submit" type="submit" disabled={busy || !password || (isSetup && !confirm)}>
                <span>{t(busy ? (isSetup ? "setupBusy" : "loginBusy") : (isSetup ? "setupSubmit" : "loginSubmit"))}</span>
                {!busy && <IconArrow size={18} />}
              </button>
            </form>
            <div className="auth-foot"><span className="status-pin" />{locale === "zh" ? "受保护的管理端点 · 仅限授权管理员" : "Protected management endpoint · authorized administrators only"}</div>
          </div>
        </section>
      </main>
    </div>
  );
}
