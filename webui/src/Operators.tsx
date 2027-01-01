import { useCallback, useEffect, useState, type FormEvent, type ReactNode } from "react";
import type { Locale, Operator, OperatorCreate, OperatorRole, OperatorTOTPSetup, OperatorUpdate } from "./types";
import type { T } from "./Dashboard";
import { ApiError, api } from "./api";
import { formatDate, shortId } from "./format";
import { IconCheck, IconCopy, IconEye, IconKey, IconLock, IconPlus, IconRefresh, IconShield, IconTrash, IconTune, IconUsers, IconX } from "./icons";

interface Props {
  locale: Locale;
  t: T;
  principalName: string;
  onUnauthorized: () => void;
}

type DialogState =
  | { kind: "create" }
  | { kind: "edit"; operator: Operator }
  | { kind: "delete"; operator: Operator }
  | { kind: "totp"; operator: Operator }
  | null;

function sameName(a: string, b: string): boolean {
  return a.trim().toLowerCase() === b.trim().toLowerCase();
}

function savedOperatorError(err: unknown, t: T, creation: boolean, onUnauthorized: () => void): string {
  if (err instanceof ApiError) {
    if (err.status === 401 || err.status === 403) { onUnauthorized(); return ""; }
    if (err.status === 409) return t("operatorsNameTaken");
    if (err.status === 400) {
      const detail = err.message.toLowerCase();
      if (detail.includes("password")) return t("operatorsPasswordRule");
      if (detail.includes("reserved")) return t("operatorsNameReserved");
      return t("operatorsInvalidName");
    }
  }
  return t(creation ? "operatorsCreateFailed" : "operatorsUpdateFailed");
}

async function copyText(text: string) {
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

export function OperatorsPage({ locale, t, principalName, onUnauthorized }: Props) {
  const [operators, setOperators] = useState<Operator[] | null>(null);
  const [loadError, setLoadError] = useState("");
  const [actionError, setActionError] = useState("");
  const [busyId, setBusyId] = useState<string | null>(null);
  const [spinning, setSpinning] = useState(false);
  const [dialog, setDialog] = useState<DialogState>(null);

  const load = useCallback(async (manual = false) => {
    if (manual) setSpinning(true);
    try {
      const next = await api.operators();
      setOperators(next);
      setLoadError("");
    } catch (err) {
      if (err instanceof ApiError && (err.status === 401 || err.status === 403)) { onUnauthorized(); return; }
      if (!manual) setLoadError(err instanceof TypeError ? t("networkError") : t("errorGeneric"));
    } finally {
      if (manual) setSpinning(false);
    }
  }, [onUnauthorized, t]);

  useEffect(() => {
    void load();
    if (dialog !== null) return;
    const timer = window.setInterval(() => { if (!document.hidden) void load(); }, 15000);
    return () => window.clearInterval(timer);
  }, [load, dialog]);

  function report(err: unknown, fallback: string) {
    if (err instanceof ApiError && (err.status === 401 || err.status === 403)) { onUnauthorized(); return; }
    setActionError(fallback);
  }

  async function toggle(op: Operator) {
    if (busyId !== null || sameName(op.name, principalName)) return;
    setBusyId(op.id); setActionError("");
    try {
      const updated = await api.updateOperator(op.id, { enabled: !op.enabled });
      setOperators(prev => prev ? prev.map(item => item.id === updated.id ? updated : item) : prev);
    } catch (err) { report(err, t("operatorsUpdateFailed")); }
    finally { setBusyId(null); }
  }

  async function confirmDelete(op: Operator) {
    if (busyId !== null || sameName(op.name, principalName)) return;
    setBusyId(op.id); setActionError("");
    try {
      await api.deleteOperator(op.id);
      setOperators(prev => prev ? prev.filter(item => item.id !== op.id) : prev);
      setDialog(null);
    } catch (err) { setDialog(null); report(err, t("operatorsDeleteFailed")); }
    finally { setBusyId(null); }
  }

  function onSaved(updated: Operator, self: boolean) {
    setDialog(null);
    if (self) { onUnauthorized(); return; }
    setOperators(prev => prev ? prev.some(item => item.id === updated.id)
      ? prev.map(item => item.id === updated.id ? updated : item)
      : [updated, ...prev] : [updated]);
  }

  return (
    <div className="page-enter">
      <section className="page-head">
        <div>
          <div className="eyebrow"><span className="pulse-dot" />{t("operatorsEyebrow")}</div>
          <h1>{t("operatorsTitle")}</h1>
          <p>{t("operatorsDesc")}</p>
        </div>
        <div className="head-actions">
          <button type="button" className="btn ghost icon-only" onClick={() => void load(true)} aria-label={t("refresh")} title={t("refresh")}><IconRefresh size={18} className={spinning ? "spin" : ""} /></button>
          <button type="button" className="btn primary" onClick={() => { setActionError(""); setDialog({ kind: "create" }); }}><IconPlus size={17} />{t("operatorsNew")}</button>
        </div>
      </section>
      <div className="operator-role-guide">
        <div><span className="operator-role admin"><IconShield size={13} />{t("operatorsRoleAdmin")}</span><p>{t("operatorsAdminHint")}</p></div>
        <div><span className="operator-role viewer"><IconEye size={13} />{t("operatorsRoleViewer")}</span><p>{t("operatorsViewerHint")}</p></div>
      </div>
      {actionError && <div className="inline-error" role="alert">{actionError}<button type="button" onClick={() => setActionError("")} aria-label={t("cancel")}><IconX size={15} /></button></div>}
      {loadError && <div className="inline-error" role="alert">{loadError}</div>}
      {!operators && !loadError && <div className="client-skeleton">{[0, 1].map(i => <div key={i} className="skeleton-row"><span /><span /><span /></div>)}</div>}
      {operators && operators.length === 0 && (
        <div className="empty-state compact"><div className="empty-art"><IconUsers size={34} /></div><h3>{t("operatorsEmptyTitle")}</h3><p>{t("operatorsEmptyDesc")}</p></div>
      )}
      {operators && operators.length > 0 && (
        <div className="table-card">
          <table className="client-table operator-table">
            <thead><tr><th>{t("operatorsColIdentity")}</th><th>{t("operatorsColRole")}</th><th>{t("operatorsColStatus")}</th><th>{t("operatorsColCreated")}</th><th className="align-right">{t("colActions")}</th></tr></thead>
            <tbody>
              {operators.map(op => {
                const self = sameName(op.name, principalName);
                return (
                  <tr key={op.id} data-operator={op.name} className={op.enabled ? "" : "row-paused"}>
                    <td data-label={t("operatorsColIdentity")}>
                      <div className="identity-cell"><div className={op.enabled ? "client-avatar" : "client-avatar paused"}>{op.name.trim().slice(0, 1).toUpperCase() || "?"}</div><div className="identity-text"><strong>{op.name}</strong><span title={op.id}>{shortId(op.id)}</span></div></div>
                    </td>
                    <td data-label={t("operatorsColRole")}>
                      <span className={`operator-role ${op.role}`}>{op.role === "admin" ? <IconShield size={13} /> : <IconEye size={13} />}{t(op.role === "admin" ? "operatorsRoleAdmin" : "operatorsRoleViewer")}</span>
                    </td>
                    <td data-label={t("operatorsColStatus")}>
                      <div className="status-cell"><span className={`status-dot ${op.enabled ? "online" : "paused"}`} /><span>{t(op.enabled ? "operatorsEnabled" : "operatorsDisabled")}</span>{self && <span className="limit-badge unlimited">{t("operatorsYou")}</span>}{op.totp_enabled && <span className="limit-badge totp-badge">{t("operatorsTOTPBadge")}</span>}</div>
                    </td>
                    <td data-label={t("operatorsColCreated")}><span className="date-cell">{formatDate(op.created_at, locale)}</span></td>
                    <td data-label={t("colActions")}>
                      <div className="row-actions">
                        <button type="button" role="switch" aria-checked={op.enabled} aria-label={t(op.enabled ? "operatorsDisableAria" : "operatorsEnableAria", { name: op.name })} title={self ? t("operatorsSelfToggle") : t(op.enabled ? "operatorsDisableAria" : "operatorsEnableAria", { name: op.name })} className={op.enabled ? "switch on" : "switch"} onClick={() => void toggle(op)} disabled={busyId !== null || self}><span /></button>
                        <button type="button" className="icon-btn" title={t("operatorsEdit")} aria-label={`${t("operatorsEdit")} — ${op.name}`} onClick={() => { setActionError(""); setDialog({ kind: "edit", operator: op }); }} disabled={busyId !== null}><IconTune size={17} /></button>
                        <button type="button" className="icon-btn" title={t("operatorsTOTP")} aria-label={`${t("operatorsTOTP")} — ${op.name}`} onClick={() => { setActionError(""); setDialog({ kind: "totp", operator: op }); }} disabled={busyId !== null}><IconLock size={17} /></button>
                        <button type="button" className="icon-btn danger" title={self ? t("operatorsSelfDelete") : t("operatorsDelete")} aria-label={`${t("operatorsDelete")} — ${op.name}`} onClick={() => { setActionError(""); setDialog({ kind: "delete", operator: op }); }} disabled={busyId !== null || self}><IconTrash size={17} /></button>
                      </div>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
      {dialog?.kind === "create" && <OperatorEditor t={t} onUnauthorized={onUnauthorized} onClose={() => setDialog(null)} onSaved={updated => onSaved(updated, false)} />}
      {dialog?.kind === "edit" && <OperatorEditor operator={dialog.operator} self={sameName(dialog.operator.name, principalName)} t={t} onUnauthorized={onUnauthorized} onClose={() => setDialog(null)} onSaved={updated => onSaved(updated, sameName(dialog.operator.name, principalName))} />}
      {dialog?.kind === "delete" && <OperatorDeleteDialog operator={dialog.operator} busy={busyId === dialog.operator.id} t={t} onClose={() => { if (busyId === null) setDialog(null); }} onConfirm={() => void confirmDelete(dialog.operator)} />}
      {dialog?.kind === "totp" && <OperatorTOTPDialog operator={dialog.operator} self={sameName(dialog.operator.name, principalName)} t={t} onUnauthorized={onUnauthorized} onClose={() => setDialog(null)} onSaved={(updated, sessionRevoked) => onSaved(updated, sameName(dialog.operator.name, principalName) && sessionRevoked)} />}
    </div>
  );
}

function OperatorModal({ children, onClose, labelledBy, locked }: { children: ReactNode; onClose: () => void; labelledBy: string; locked: boolean }) {
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => { if (e.key === "Escape" && !locked) onClose(); };
    document.addEventListener("keydown", onKey);
    const before = document.body.style.overflow;
    document.body.style.overflow = "hidden";
    return () => { document.removeEventListener("keydown", onKey); document.body.style.overflow = before; };
  }, [locked, onClose]);
  return (
    <div className="modal-layer" onMouseDown={e => { if (e.target === e.currentTarget && !locked) onClose(); }}>
      <div className="modal" role="dialog" aria-modal="true" aria-labelledby={labelledBy}>{children}</div>
    </div>
  );
}

function OperatorEditor({ operator, self, t, onClose, onSaved, onUnauthorized }: {
  operator?: Operator; self?: boolean; t: T; onClose: () => void; onSaved: (updated: Operator) => void; onUnauthorized: () => void;
}) {
  const editing = operator !== undefined;
  const [name, setName] = useState(operator?.name ?? "");
  const [role, setRole] = useState<OperatorRole>(operator?.role ?? "viewer");
  const [password, setPassword] = useState("");
  const [confirm, setConfirm] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const titleId = "operator-editor-title";

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (busy) return;
    const clean = name.trim();
    if (!clean) { setError(t("operatorsNameRequired")); return; }
    if (!editing) {
      const length = [...password].length;
      if (length < 10 || length > 128) { setError(t("operatorsPasswordRule")); return; }
      if (password !== confirm) { setError(t("operatorsPasswordMismatch")); return; }
    } else if (password !== "" && password !== confirm) {
      setError(t("operatorsPasswordMismatch")); return;
    }
    setBusy(true); setError("");
    try {
      let updated: Operator;
      if (editing) {
        const patch: OperatorUpdate = {};
        if (clean !== operator.name) patch.name = clean;
        if (role !== operator.role) patch.role = role;
        if (password !== "") patch.password = password;
        if (Object.keys(patch).length === 0) { onClose(); return; }
        updated = await api.updateOperator(operator.id, patch);
      } else {
        const input: OperatorCreate = { name: clean, role, password };
        updated = await api.createOperator(input);
      }
      onSaved(updated);
    } catch (err) {
      setError(savedOperatorError(err, t, !editing, onUnauthorized));
    } finally { setBusy(false); }
  }

  return (
    <OperatorModal onClose={onClose} labelledBy={titleId} locked={busy}>
      <form onSubmit={submit} noValidate>
        <div className="modal-head"><div className="modal-icon">{editing ? <IconTune size={21} /> : <IconKey size={21} />}</div><div><h2 id={titleId}>{t(editing ? "operatorsEditTitle" : "operatorsCreateTitle")}</h2><p>{t(editing ? "operatorsEditDesc" : "operatorsCreateDesc")}</p></div></div>
        <div className="access-field">
          <label htmlFor="operator-name" className="field-label">{t("operatorsNameLabel")}</label>
          <input id="operator-name" className="text-input" autoFocus autoComplete="off" spellCheck={false} value={name} onChange={e => { setName(e.target.value); setError(""); }} placeholder={t("operatorsNamePlaceholder")} maxLength={64} disabled={busy} />
          <p className="field-hint">{t("operatorsNameHint")}</p>
        </div>
        <div className="access-field">
          <label htmlFor="operator-role" className="field-label">{t("operatorsRoleLabel")}</label>
          <select id="operator-role" className="text-input operator-select" value={role} onChange={e => { setRole(e.target.value as OperatorRole); setError(""); }} disabled={busy}>
            <option value="viewer">{t("operatorsRoleViewerOption")}</option>
            <option value="admin">{t("operatorsRoleAdminOption")}</option>
          </select>
          <p className="field-hint">{t(role === "admin" ? "operatorsAdminHint" : "operatorsViewerHint")}</p>
        </div>
        <div className="access-field">
          <label htmlFor="operator-password" className="field-label">{t(editing ? "operatorsNewPasswordLabel" : "operatorsPasswordLabel")}</label>
          <input id="operator-password" className="text-input" type="password" autoComplete="new-password" spellCheck={false} value={password} onChange={e => { setPassword(e.target.value); setError(""); }} placeholder={t(editing ? "operatorsPasswordKeep" : "operatorsPasswordPlaceholder")} maxLength={128} disabled={busy} />
          <p className="field-hint">{t(editing ? "operatorsPasswordEditHint" : "operatorsPasswordHint")}</p>
        </div>
        <div className="access-field">
          <label htmlFor="operator-confirm" className="field-label">{t("operatorsConfirmLabel")}</label>
          <input id="operator-confirm" className="text-input" type="password" autoComplete="new-password" spellCheck={false} value={confirm} onChange={e => { setConfirm(e.target.value); setError(""); }} placeholder={t("operatorsConfirmPlaceholder")} maxLength={128} disabled={busy} />
        </div>
        <div className="access-note">{t("operatorsRevokeNote")}</div>
        {self && <div className="access-note operator-self-note">{t("operatorsEditingSelf")}</div>}
        {error && <div className="form-error" role="alert">{error}</div>}
        <div className="modal-actions">
          <button type="button" className="btn ghost" onClick={onClose} disabled={busy}>{t("cancel")}</button>
          <button type="submit" className="btn primary" disabled={busy}>{busy ? <span className="spinner small dark" /> : editing ? <IconCheck size={16} /> : <IconPlus size={16} />}{t(busy ? (editing ? "operatorsSaving" : "operatorsCreating") : editing ? "operatorsSave" : "operatorsCreateSubmit")}</button>
        </div>
      </form>
    </OperatorModal>
  );
}

function OperatorDeleteDialog({ operator, busy, t, onClose, onConfirm }: { operator: Operator; busy: boolean; t: T; onClose: () => void; onConfirm: () => void }) {
  const titleId = "operator-delete-title";
  return (
    <OperatorModal onClose={onClose} labelledBy={titleId} locked={busy}>
      <div className="modal-head"><div className="modal-icon danger"><IconTrash size={21} /></div><div><h2 id={titleId}>{t("operatorsDeleteTitle")}</h2><p>{t("operatorsDeleteDesc", { name: operator.name })}</p></div></div>
      <div className="access-note">{t("operatorsDeleteNote")}</div>
      <div className="modal-actions">
        <button type="button" className="btn ghost" onClick={onClose} disabled={busy}>{t("cancel")}</button>
        <button type="button" className="btn danger-btn" onClick={onConfirm} disabled={busy}>{busy ? <span className="spinner small dark" /> : <IconTrash size={16} />}{t(busy ? "operatorsDeleting" : "operatorsDeleteSubmit")}</button>
      </div>
    </OperatorModal>
  );
}

function OperatorTOTPDialog({ operator, self, t, onClose, onSaved, onUnauthorized }: {
  operator: Operator; self: boolean; t: T; onClose: () => void; onSaved: (updated: Operator, sessionRevoked: boolean) => void; onUnauthorized: () => void;
}) {
  const [setup, setSetup] = useState<OperatorTOTPSetup | null>(null);
  const [code, setCode] = useState("");
  const [busy, setBusy] = useState<"begin" | "confirm" | "disable" | "regenerate" | null>(null);
  const [error, setError] = useState("");
  const [copied, setCopied] = useState<"" | "secret" | "uri" | "recovery">("");
  const [recovery, setRecovery] = useState<{ operator: Operator; codes: string[]; sessionRevoked: boolean } | null>(null);
  const [saved, setSaved] = useState(false);
  const titleId = "operator-totp-title";
  const enabled = operator.totp_enabled;

  function fail(err: unknown, fallback: string) {
    if (err instanceof ApiError && (err.status === 401 || err.status === 403)) { onUnauthorized(); return; }
    if (err instanceof ApiError && err.status === 409) { setError(t("operatorsTOTPConflict")); return; }
    setError(fallback);
  }

  async function copy(field: "secret" | "uri" | "recovery", value: string) {
    try {
      await copyText(value);
      setCopied(field);
      window.setTimeout(() => setCopied(current => current === field ? "" : current), 1500);
    } catch { /* ignore */ }
  }

  async function begin() {
    if (busy !== null) return;
    setBusy("begin"); setError("");
    try {
      const started = await api.beginOperatorTOTP(operator.id);
      setSetup(started.totp);
      setCode("");
    } catch (err) {
      fail(err, t("operatorsTOTPBeginFailed"));
    } finally { setBusy(null); }
  }

  async function confirm(e: FormEvent) {
    e.preventDefault();
    if (busy !== null || setup === null) return;
    setBusy("confirm"); setError("");
    try {
      const result = await api.confirmOperatorTOTP(operator.id, code.trim());
      setRecovery({ operator: result.operator, codes: result.recovery_codes, sessionRevoked: self });
      setSaved(false);
    } catch (err) {
      if (err instanceof ApiError && err.status === 400 && err.message.toLowerCase().includes("verification code")) {
        setError(t("operatorsTOTPInvalidCode"));
      } else {
        fail(err, t("operatorsTOTPConfirmFailed"));
      }
    } finally { setBusy(null); }
  }

  async function disable() {
    if (busy !== null) return;
    setBusy("disable"); setError("");
    try {
      await api.disableOperatorTOTP(operator.id);
      onSaved({ ...operator, totp_enabled: false, totp_recovery_remaining: 0 }, true);
    } catch (err) {
      fail(err, t("operatorsTOTPDisableFailed"));
    } finally { setBusy(null); }
  }

  async function regenerate() {
    if (busy !== null) return;
    setBusy("regenerate"); setError("");
    try {
      const result = await api.regenerateOperatorTOTPRecoveryCodes(operator.id);
      setRecovery({ operator: result.operator, codes: result.recovery_codes, sessionRevoked: false });
      setSaved(false);
    } catch (err) {
      fail(err, t("operatorsTOTPRecoveryRegenerateFailed"));
    } finally { setBusy(null); }
  }

  if (recovery !== null) {
    return (
      <OperatorModal onClose={() => undefined} labelledBy={titleId} locked>
        <div className="modal-head"><div className="modal-icon"><IconKey size={21} /></div><div><h2 id={titleId}>{t("operatorsTOTPRecoveryTitle")}</h2><p>{t("operatorsTOTPRecoveryDesc", { name: recovery.operator.name })}</p></div></div>
        <div className="secret-card totp-recovery-card">
          <div className="secret-head"><div><strong>{recovery.operator.name}</strong><span className="status-inline">{t("operatorsTOTPRecoveryCount", { count: recovery.codes.length })}</span></div></div>
          <div className="recovery-grid" role="list" aria-label={t("operatorsTOTPRecoveryTitle")}>
            {recovery.codes.map(item => <code key={item} role="listitem">{item}</code>)}
          </div>
          <div className="recovery-actions">
            <button type="button" className="btn ghost" onClick={() => void copy("recovery", recovery.codes.join("\n"))}>{copied === "recovery" ? <IconCheck size={15} /> : <IconCopy size={15} />}{t(copied === "recovery" ? "copied" : "operatorsTOTPRecoveryCopyAll")}</button>
          </div>
        </div>
        <div className="access-note">{t("operatorsTOTPRecoveryOnce")}</div>
        <label className="recovery-saved"><input type="checkbox" checked={saved} onChange={e => setSaved(e.target.checked)} /><span>{t("operatorsTOTPRecoverySaved")}</span></label>
        <div className="modal-actions">
          <button type="button" className="btn primary" disabled={!saved} onClick={() => onSaved(recovery.operator, recovery.sessionRevoked)}>{t("operatorsTOTPRecoveryClose")}</button>
        </div>
      </OperatorModal>
    );
  }

  if (enabled) {
    return (
      <OperatorModal onClose={onClose} labelledBy={titleId} locked={busy !== null}>
        <div className="modal-head"><div className="modal-icon"><IconLock size={21} /></div><div><h2 id={titleId}>{t("operatorsTOTPEnabledTitle")}</h2><p>{t("operatorsTOTPEnabledDesc", { name: operator.name })}</p></div></div>
        <div className="access-note">{t("operatorsTOTPDisableNote")}</div>
        <div className="totp-recovery-status">
          <div><strong>{t("operatorsTOTPRecoveryRemaining", { remaining: operator.totp_recovery_remaining })}</strong><p>{t("operatorsTOTPRecoveryRegenerateNote")}</p></div>
          <button type="button" className="btn ghost" onClick={() => void regenerate()} disabled={busy !== null}>{busy === "regenerate" ? <span className="spinner small" /> : <IconRefresh size={16} />}{t(busy === "regenerate" ? "operatorsTOTPRecoveryRegenerating" : "operatorsTOTPRecoveryRegenerate")}</button>
        </div>
        {self && <div className="access-note operator-self-note">{t("operatorsTOTPSelfNote")}</div>}
        {error && <div className="form-error" role="alert">{error}</div>}
        <div className="modal-actions">
          <button type="button" className="btn ghost" onClick={onClose} disabled={busy !== null}>{t("cancel")}</button>
          <button type="button" className="btn danger-btn" onClick={() => void disable()} disabled={busy !== null}>{busy === "disable" ? <span className="spinner small dark" /> : <IconLock size={16} />}{t(busy === "disable" ? "operatorsTOTPDisabling" : "operatorsTOTPDisable")}</button>
        </div>
      </OperatorModal>
    );
  }

  if (setup === null) {
    return (
      <OperatorModal onClose={onClose} labelledBy={titleId} locked={busy !== null}>
        <div className="modal-head"><div className="modal-icon"><IconLock size={21} /></div><div><h2 id={titleId}>{t("operatorsTOTPBeginTitle")}</h2><p>{t("operatorsTOTPBeginDesc", { name: operator.name })}</p></div></div>
        <div className="access-note">{t("operatorsTOTPBeginNote")}</div>
        {self && <div className="access-note operator-self-note">{t("operatorsTOTPSelfNote")}</div>}
        {error && <div className="form-error" role="alert">{error}</div>}
        <div className="modal-actions">
          <button type="button" className="btn ghost" onClick={onClose} disabled={busy !== null}>{t("cancel")}</button>
          <button type="button" className="btn primary" onClick={() => void begin()} disabled={busy !== null}>{busy === "begin" ? <span className="spinner small dark" /> : <IconKey size={16} />}{t(busy === "begin" ? "operatorsTOTPGenerating" : "operatorsTOTPBegin")}</button>
        </div>
      </OperatorModal>
    );
  }

  return (
    <OperatorModal onClose={onClose} labelledBy={titleId} locked={busy !== null}>
      <form onSubmit={confirm} noValidate>
        <div className="modal-head"><div className="modal-icon"><IconShield size={21} /></div><div><h2 id={titleId}>{t("operatorsTOTPSetupTitle")}</h2><p>{t("operatorsTOTPSetupDesc")}</p></div></div>
        <div className="secret-card totp-setup-card">
          <div className="secret-head"><div><strong>{setup.issuer} · {setup.account}</strong><span className="status-inline">{setup.algorithm} · {setup.digits} digits · {setup.period_seconds}s</span></div></div>
          <div className="secret-field">
            <label>{t("operatorsTOTPSecretLabel")}</label>
            <div className="seed-row"><code>{setup.secret}</code><button type="button" onClick={() => void copy("secret", setup.secret)} aria-label={t("copy")} title={t("copy")}>{copied === "secret" ? <IconCheck size={16} /> : <IconCopy size={16} />}</button></div>
          </div>
          <div className="secret-field">
            <label>{t("operatorsTOTPURILabel")}</label>
            <div className="seed-row"><code>{setup.uri}</code><button type="button" onClick={() => void copy("uri", setup.uri)} aria-label={t("copy")} title={t("copy")}>{copied === "uri" ? <IconCheck size={16} /> : <IconCopy size={16} />}</button></div>
          </div>
        </div>
        <div className="access-field totp-code-field">
          <label htmlFor="operator-totp-code" className="field-label">{t("operatorsTOTPCodeLabel")}</label>
          <input id="operator-totp-code" className="text-input totp-code-input" autoFocus autoComplete="one-time-code" inputMode="numeric" type="text" value={code} onChange={e => { setCode(e.target.value); if (error) setError(""); }} placeholder={t("operatorsTOTPCodePlaceholder")} maxLength={7} spellCheck={false} disabled={busy !== null} />
        </div>
        <div className="access-note">{t("operatorsTOTPSecretOnce")}</div>
        {self && <div className="access-note operator-self-note">{t("operatorsTOTPSelfNote")}</div>}
        {error && <div className="form-error" role="alert">{error}</div>}
        <div className="modal-actions">
          <button type="button" className="btn ghost" onClick={onClose} disabled={busy !== null}>{t("cancel")}</button>
          <button type="submit" className="btn primary" disabled={busy !== null || code.trim() === ""}>{busy === "confirm" ? <span className="spinner small dark" /> : <IconCheck size={16} />}{t(busy === "confirm" ? "operatorsTOTPConfirming" : "operatorsTOTPConfirm")}</button>
        </div>
      </form>
    </OperatorModal>
  );
}
