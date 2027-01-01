import { StrictMode, useCallback, useEffect, useState } from "react";
import { createRoot } from "react-dom/client";
import "./styles.css";
import { api } from "./api";
import { translate, type MessageKey } from "./i18n";
import type { Locale, Principal } from "./types";
import { AuthScreen, LanguageButton } from "./Auth";
import { Dashboard, type T } from "./Dashboard";
import { IconRefresh, LogoMark } from "./icons";

type Mode = "loading" | "offline" | "setup" | "login" | "ready";
function initialLocale(): Locale {
  try {
    const saved = window.localStorage.getItem("lc.relay.locale");
    if (saved === "zh" || saved === "en") return saved;
  } catch { /* storage can be disabled */ }
  return navigator.language.toLowerCase().startsWith("zh") ? "zh" : "en";
}

function Root() {
  const [locale, setLocale] = useState<Locale>(initialLocale);
  const [mode, setMode] = useState<Mode>("loading");
  const [principal, setPrincipal] = useState<Principal | null>(null);
  const t: T = useCallback((key: MessageKey, vars?: Record<string, string | number>) => translate(locale, key, vars), [locale]);

  useEffect(() => {
    document.documentElement.lang = locale === "zh" ? "zh-CN" : "en";
    document.title = locale === "zh" ? "LC Relay · 控制台" : "LC Relay · Dashboard";
    try { window.localStorage.setItem("lc.relay.locale", locale); } catch { /* ignore */ }
  }, [locale]);

  const detect = useCallback(async (showLoading = true) => {
    if (showLoading) setMode("loading");
    try {
      const status = await api.authStatus();
      setPrincipal(status.authenticated
        ? { role: status.role === "admin" ? "admin" : "viewer", name: status.name || "Administrator" }
        : null);
      setMode(status.authenticated ? "ready" : status.initialized ? "login" : "setup");
    } catch {
      setMode("offline");
    }
  }, []);

  useEffect(() => { void detect(); }, [detect]);

  const toggleLocale = useCallback(() => setLocale(current => current === "zh" ? "en" : "zh"), []);
  const onSetup = useCallback(async (password: string) => {
    await api.setup(password);
    setPrincipal({ role: "admin", name: "Primary administrator" });
    setMode("ready");
  }, []);
  const onLogin = useCallback(async (username: string, password: string, totp: string, recoveryCode: string) => {
    const session = await api.login(username, password, totp, recoveryCode);
    setPrincipal({ role: session.role === "admin" ? "admin" : "viewer", name: session.name || username || "Administrator" });
    setMode("ready");
  }, []);
  const onLogout = useCallback(() => { setPrincipal(null); setMode("login"); void api.logout().catch(() => undefined); }, []);

  if (mode === "loading" || mode === "offline") {
    return (
      <div className="boot-screen">
        <div className="auth-ambient ambient-one" /><div className="auth-ambient ambient-two" />
        <div className="boot-card">
          <LogoMark size={54} />
          <div className="brand-word boot-word">lc<span>relay</span></div>
          {mode === "loading" ? <><span className="spinner" /><p>{t("loading")}</p></> : <><div className="boot-offline"><span className="status-dot offline" />{t("networkError")}</div><button type="button" className="btn primary" onClick={() => void detect()}><IconRefresh size={17} />{t("retry")}</button></>}
          <LanguageButton locale={locale} onClick={toggleLocale} />
        </div>
      </div>
    );
  }
  if (mode === "setup" || mode === "login") {
    return <AuthScreen mode={mode} locale={locale} t={t} onToggleLocale={toggleLocale} onSetup={onSetup} onLogin={onLogin} />;
  }
  return <Dashboard locale={locale} t={t} principal={principal ?? { role: "admin", name: "Administrator" }} onToggleLocale={toggleLocale} onLogout={onLogout} />;
}

createRoot(document.getElementById("root")!).render(<StrictMode><Root /></StrictMode>);
