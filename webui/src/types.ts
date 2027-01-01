export interface Traffic {
  online: number;
  rx_bytes: number;
  tx_bytes: number;
  payload_rx_bytes: number;
  payload_tx_bytes: number;
  overhead_rx_bytes: number;
  overhead_tx_bytes: number;
  last_seen?: string;
}

export type TransportMode = "https" | "grpc" | "ws" | "httpupgrade" | "quic";
export type TransportFingerprint = "golang" | "chrome" | "firefox" | "safari" | "edge" | "ios";
export type QUICPacketObfuscation = "none" | "salamander" | "salamander-native";
export type TrafficProfile = "legacy" | "browser";

export interface TransportConfig {
  mode: TransportMode;
  path: string;
  fingerprint: TransportFingerprint;
  lc_tls_hybrid_pq?: boolean;
  lc_inner_hybrid_pq?: boolean;
  lc_traffic_profile?: TrafficProfile;
  lc_jitter_ms?: number;
  lc_chaff_burst?: number;
  lc_opening_padding?: number;
  padding_blocks: number;
  idle_cover_ms: number;
  lc_quic_packet_obfuscation?: QUICPacketObfuscation;
  lc_quic_packet_password?: string;
  lc_quic_datagrams?: boolean;
  lc_quic_datagram_fragment_size?: number;
  lc_quic_datagram_fragment_redundancy?: number;
  lc_quic_datagram_padding?: boolean;
  lc_quic_datagram_fec?: boolean;
  lc_quic_datagram_jitter_ms?: number;
}

export interface TransportUsage {
  mode: TransportMode;
  active: number;
  accepted: number;
  record_rx_bytes: number;
  record_tx_bytes: number;
  payload_rx_bytes: number;
  payload_tx_bytes: number;
  overhead_rx_bytes: number;
  overhead_tx_bytes: number;
}

export interface TransportUpdate {
  transport: TransportConfig;
  transport_usage: TransportUsage[];
}

export interface Overview {
  product: string;
  profile: "root" | "rootless";
  version: string;
  commit: string;
  build_date?: string;
  started_at: string;
  uptime_seconds: number;
  host: string;
  listen: string;
  stream_path: string;
  server_public_key: string;
  certificate_fingerprint: string;
  transport: TransportConfig;
  transport_usage: TransportUsage[];
  traffic: Traffic;
  clients_total: number;
  clients_enabled: number;
}

export interface Client {
  id: string;
  name: string;
  public_key: string;
  enabled: boolean;
  created_at: string;
  expires_at?: string;
  max_devices: number;
  expired: boolean;
  online: number;
  rx_bytes: number;
  tx_bytes: number;
  payload_rx_bytes: number;
  payload_tx_bytes: number;
  overhead_rx_bytes: number;
  overhead_tx_bytes: number;
  traffic_quota_bytes: number;
  traffic_used_bytes: number;
  traffic_quota_exhausted: boolean;
  traffic_rate_bytes_per_sec: number;
  transport_traffic: TransportUsage[];
  last_seen?: string;
}

export interface ClientUpdate {
  name?: string;
  enabled?: boolean;
  expires_at?: string | null;
  max_devices?: number;
  traffic_quota_bytes?: number;
  traffic_rate_bytes_per_sec?: number;
}

export interface CreatedClient {
  client: Client;
  private_key_seed: string;
}

export interface NotificationStatus {
  enabled: boolean;
  configured: boolean;
  signature_configured: boolean;
  endpoint?: string;
  queued: number;
  delivered: number;
  failed: number;
  dropped: number;
  last_attempt_at?: string;
  last_success_at?: string;
  last_error?: string;
}

export interface NotificationsResponse {
  notifications: NotificationStatus;
}

export interface NotificationUpdate {
  enabled?: boolean;
  url?: string;
  signing_secret?: string;
  clear_url?: true;
  clear_signing_secret?: true;
}

/** Server-side roles. The cookie is opaque; the server binds every session to its role. */
export type OperatorRole = "admin" | "viewer";

/** Authenticated control-plane identity. A viewer never receives admin UI. */
export interface Principal {
  role: OperatorRole;
  name: string;
}

export interface AuthStatus {
  initialized: boolean;
  authenticated: boolean;
  role?: OperatorRole;
  name?: string;
}

export interface Operator {
  id: string;
  name: string;
  role: OperatorRole;
  enabled: boolean;
  totp_enabled: boolean;
  totp_recovery_remaining: number;
  created_at: string;
}

export interface OperatorTOTPSetup {
  secret: string;
  uri: string;
  issuer: string;
  account: string;
  algorithm: string;
  digits: number;
  period_seconds: number;
}

export interface OperatorTOTPBegin {
  operator: Operator;
  totp: OperatorTOTPSetup;
}

export interface OperatorTOTPRecovery {
  operator: Operator;
  recovery_codes: string[];
}

export interface OperatorCreate {
  name: string;
  role: OperatorRole;
  password: string;
}

export interface OperatorUpdate {
  name?: string;
  role?: OperatorRole;
  password?: string;
  enabled?: boolean;
}

/** Metadata-only record of a successful administrator mutation. */
export interface AuditEvent {
  sequence: number;
  timestamp: string;
  actor: string;
  operator?: string;
  role: OperatorRole;
  action: string;
  method: string;
  path: string;
  status: number;
}

/** Newest-first bounded history. total_recorded is the last assigned sequence. */
export interface AuditHistory {
  events: AuditEvent[];
  capacity: number;
  total_recorded: number;
}

/** Outcome of one administrator sign-in attempt. Never carries credentials. */
export interface AuthAuditEvent {
  sequence: number;
  timestamp: string;
  outcome: "success" | "failure";
  name: string;
  operator?: string;
  role?: OperatorRole;
  method: string;
  path: string;
  status: number;
}

/** Newest-first bounded sign-in history, independent of the mutation trail. */
export interface AuthAuditHistory {
  events: AuthAuditEvent[];
  capacity: number;
  total_recorded: number;
}

export type Locale = "en" | "zh";
