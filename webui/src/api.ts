import type { AuditHistory, AuthAuditHistory, AuthStatus, Operator, OperatorCreate, OperatorTOTPBegin, OperatorTOTPRecovery, OperatorUpdate } from "./types";

const MARKER = "dashboard";

export class ApiError extends Error {
  status: number;
  code?: string;
  constructor(status: number, message: string, code?: string) {
    super(message);
    this.status = status;
    this.code = code;
    this.name = "ApiError";
  }
}

async function parseError(response: Response): Promise<{ message: string; code?: string }> {
  try {
    const data = await response.json();
    return {
      message: typeof data.error === "string" ? data.error : response.statusText,
      code: typeof data.code === "string" ? data.code : undefined
    };
  } catch {
    return { message: response.statusText || "Request failed" };
  }
}

async function request<T>(path: string, init: RequestInit = {}): Promise<T> {
  const headers = new Headers(init.headers);
  headers.set("X-LC-Request", MARKER);
  if (init.body !== undefined) headers.set("Content-Type", "application/json");
  const response = await fetch(path, {
    ...init,
    headers,
    credentials: "same-origin",
    cache: "no-store"
  });
  if (!response.ok) {
    const parsed = await parseError(response);
    throw new ApiError(response.status, parsed.message, parsed.code);
  }
  if (response.status === 204) return undefined as T;
  return (await response.json()) as T;
}

export const api = {
  authStatus: () => request<AuthStatus>("/api/auth/status"),
  setup: (password: string) => request<AuthStatus>("/api/setup", {
    method: "POST", body: JSON.stringify({ password })
  }),
  // An empty username selects the built-in primary administrator login, which
  // never uses TOTP or recovery codes. Named accounts may supply either an
  // optional 6-digit code or one unused recovery code.
  login: (username: string, password: string, totp = "", recoveryCode = "") => request<AuthStatus>("/api/auth/login", {
    method: "POST",
    body: JSON.stringify(username
      ? (recoveryCode ? { username, password, recovery_code: recoveryCode } : totp ? { username, password, totp } : { username, password })
      : { password })
  }),
  logout: () => request<void>("/api/auth/logout", { method: "POST", body: "{}" }),
  overview: () => request<import("./types").Overview>("/api/overview"),
  updateTransport: (transport: import("./types").TransportConfig) =>
    request<import("./types").TransportUpdate>("/api/transport", {
      method: "PUT", body: JSON.stringify({ transport })
    }),
  notifications: () => request<import("./types").NotificationsResponse>("/api/notifications"),
  updateNotifications: (patch: import("./types").NotificationUpdate) =>
    request<import("./types").NotificationsResponse>("/api/notifications", {
      method: "PUT", body: JSON.stringify(patch)
    }),
  testNotification: () => request<import("./types").NotificationsResponse>("/api/notifications/test", {
    method: "POST", body: "{}"
  }),
  clients: async () => (await request<{ clients: import("./types").Client[] }>("/api/clients")).clients,
  createClient: (name: string) => request<import("./types").CreatedClient>("/api/clients", {
    method: "POST", body: JSON.stringify({ name })
  }),
  updateClient: async (id: string, patch: import("./types").ClientUpdate) =>
    (await request<{ client: import("./types").Client }>(`/api/clients/${encodeURIComponent(id)}`, {
      method: "PATCH", body: JSON.stringify(patch)
    })).client,
  deleteClient: (id: string) => request<void>(`/api/clients/${encodeURIComponent(id)}`, { method: "DELETE" }),
  resetClientTraffic: async (id: string) =>
    (await request<{ client: import("./types").Client }>(`/api/clients/${encodeURIComponent(id)}/reset-traffic`, {
      method: "POST", body: "{}"
    })).client,
  rotateClient: (id: string) => request<import("./types").CreatedClient>(`/api/clients/${encodeURIComponent(id)}/rotate`, {
    method: "POST", body: "{}"
  }),
  operators: async () => (await request<{ operators: Operator[] }>("/api/operators")).operators,
  audit: () => request<AuditHistory>("/api/audit"),
  authAudit: () => request<AuthAuditHistory>("/api/auth-audit"),
  createOperator: async (input: OperatorCreate) =>
    (await request<{ operator: Operator }>("/api/operators", {
      method: "POST", body: JSON.stringify(input)
    })).operator,
  updateOperator: async (id: string, patch: OperatorUpdate) =>
    (await request<{ operator: Operator }>(`/api/operators/${encodeURIComponent(id)}`, {
      method: "PATCH", body: JSON.stringify(patch)
    })).operator,
  deleteOperator: (id: string) => request<void>(`/api/operators/${encodeURIComponent(id)}`, { method: "DELETE" }),
  beginOperatorTOTP: (id: string) => request<OperatorTOTPBegin>(`/api/operators/${encodeURIComponent(id)}/totp`, {
    method: "POST", body: "{}"
  }),
  confirmOperatorTOTP: (id: string, code: string) =>
    request<OperatorTOTPRecovery>(`/api/operators/${encodeURIComponent(id)}/totp/confirm`, {
      method: "POST", body: JSON.stringify({ code })
    }),
  regenerateOperatorTOTPRecoveryCodes: (id: string) =>
    request<OperatorTOTPRecovery>(`/api/operators/${encodeURIComponent(id)}/totp/recovery-codes`, {
      method: "POST", body: "{}"
    }),
  disableOperatorTOTP: (id: string) => request<void>(`/api/operators/${encodeURIComponent(id)}/totp`, { method: "DELETE" }),
  bundle: async (id: string): Promise<Blob> => {
    const response = await fetch(`/api/clients/${encodeURIComponent(id)}/bundle`, {
      headers: { "X-LC-Request": MARKER }, credentials: "same-origin", cache: "no-store"
    });
    if (!response.ok) {
      const parsed = await parseError(response);
      throw new ApiError(response.status, parsed.message, parsed.code);
    }
    return response.blob();
  }
};
