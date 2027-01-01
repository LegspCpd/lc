import type { Locale } from "./types";

const en = {
  tagline: "PRIVATE ACCESS INFRASTRUCTURE",
  loading: "Establishing secure view…",
  language: "中文",
  setupEyebrow: "FIRST BOOT",
  setupTitle: "Create your control plane.",
  setupDesc: "Set the administrator password for this LC Relay instance. It is hashed on the relay and never stored in plain text.",
  loginEyebrow: "CONTROL PLANE",
  loginTitle: "Welcome back.",
  loginDesc: "Unlock the LC Relay dashboard to manage identities and inspect live session telemetry.",
  password: "Administrator password",
  passwordPlaceholder: "Enter your password",
  passwordHint: "10–128 characters. Use a passphrase or a password manager.",
  confirmPassword: "Confirm password",
  confirmPlaceholder: "Repeat the password",
  mismatch: "The passwords do not match.",
  tooShort: "Use at least 10 characters.",
  setupSubmit: "Initialize dashboard",
  setupBusy: "Creating control plane…",
  loginSubmit: "Unlock dashboard",
  loginBusy: "Unlocking…",
  invalidLogin: "That password was not accepted. Please try again.",
  setupFailed: "The control plane could not be initialized.",
  loginFailed: "Unable to sign in right now.",
  loginThrottled: "Too many failed attempts. Try again shortly.",
  totpCode: "Verification code",
  totpPlaceholder: "6-digit code (if enabled)",
  totpHint: "Only needed when two-factor authentication is enabled for this named account.",
  totpRequired: "Enter the current verification code for this account.",
  totpInvalid: "That verification code was not accepted.",
  recoveryCode: "Recovery code",
  recoveryPlaceholder: "XXXXX-XXXXX",
  recoveryHint: "Use one unused recovery code if your authenticator is unavailable. Each code works once.",
  recoveryUse: "Use a recovery code instead",
  recoveryUseTotp: "Use an authenticator code instead",
  recoveryRequired: "Enter an unused recovery code for this account.",
  recoveryInvalid: "That recovery code was not accepted or was already used.",
  setupNoteTitle: "A quiet place to manage private access.",
  setupNote1: "Ed25519 identities are generated locally on your relay.",
  setupNote2: "Traffic is carried inside a single TLS 1.3 stream.",
  setupNote3: "The admin session is HttpOnly and SameSite-Strict.",
  showPassword: "Show password",
  hidePassword: "Hide password",
  navOverview: "Overview",
  navClients: "Clients",
  navGuide: "Connect",
  navWorkspace: "WORKSPACE",
  navSystem: "SYSTEM",
  relayMode: "RELAY CONTROL",
  signOut: "Sign out",
  footerRole: "Administrator",
  footNote: "LC Relay · Private by construction",
  overviewEyebrow: "LIVE CONTROL PLANE",
  overviewTitle: "Your relay, at a glance.",
  overviewDesc: "Live health, endpoint details and identity telemetry for this LC Relay node.",
  relayOnline: "Relay online",
  activeSessions: "Active sessions",
  enabledClients: "Enabled clients",
  ofEnrolled: "of {total} enrolled",
  delivered: "Effective payload to clients",
  received: "Effective payload from clients",
  sinceRestart: "Since this process started",
  trafficLedgerTitle: "Payload vs. protocol overhead",
  trafficLedgerBadge: "LC-1 accounting",
  trafficToClients: "To clients · downlink",
  trafficFromClients: "From clients · uplink",
  trafficPayload: "Effective application payload",
  trafficOverhead: "LC-1 encapsulation overhead",
  trafficRecord: "Authenticated record bytes",
  trafficPayloadHint: "Bytes actually transferred between SOCKS5 sessions and their destinations.",
  trafficOverheadHint: "Record bytes minus effective payload: LC-1 authentication and handshake, frame headers, authentication tags, padding, control records and idle cover. This is never counted as payload.",
  trafficOuterHint: "Record bytes stop at the carrier boundary. TLS, TCP/UDP, HTTP/2, WebSocket, gRPC message, HTTP Upgrade and QUIC framing are outside this ledger.",
  trafficWindowNote: "Counter window starts with the relay process at {time}. A restart or upgrade opens a fresh, zeroed window; these counters live in relay memory and are not a durable traffic history.",
  endpointTitle: "Relay endpoint",
  endpointDesc: "Connection details for this node. The path and ports are private deployment values.",
  publicHost: "Public host",
  relayListen: "Relay listen",
  streamPath: "Encrypted path",
  serverIdentity: "Server identity",
  certFingerprint: "Certificate SHA-256",
  copy: "Copy",
  copied: "Copied",
  endpointNote: "Clients receive these values automatically inside their configuration bundle. Private keys are only released through an authenticated bundle download.",
  fabricTitle: "Built for the background.",
  fabricDesc: "One mutually authenticated TLS 1.3 stream per session. The wire looks like an ordinary HTTPS exchange and invalid probes receive a quiet cover response.",
  fabricPoint1: "No plaintext credentials on the wire",
  fabricPoint2: "Short-lived signed outer tickets",
  fabricPoint3: "Replay protection and forward secrecy",
  runtimeTitle: "Runtime",
  runtimeUptime: "Uptime",
  runtimeProfile: "Deployment profile",
  profileRoot: "Root-assisted",
  profileRootless: "Rootless user",
  runtimeVersion: "Relay version",
  runtimeCommit: "Build commit",
  quickTitle: "Quick path",
  quickDesc: "Bring a new device online in three steps.",
  quickAction: "Manage clients",
  quickStep1: "Issue a client identity",
  quickStep2: "Download its .zip bundle",
  quickStep3: "Run lc client with the included config",
  clientsEyebrow: "IDENTITY VAULT",
  clientsTitle: "Client identities",
  clientsDesc: "Issue, pause, rotate and revoke device identities. Set session limits and expiry dates to control ongoing access.",
  newClient: "New client",
  searchPlaceholder: "Search by name or identity…",
  allClients: "All",
  activeClients: "Enabled",
  pausedClients: "Paused",
  emptyTitle: "No identities yet",
  emptyDesc: "Create your first client identity. A ready-to-run configuration bundle will be generated for it.",
  emptyFilterTitle: "Nothing matches",
  emptyFilterDesc: "Try a different search or filter.",
  createFirst: "Create first client",
  colIdentity: "Identity",
  colStatus: "Status",
  colTraffic: "Payload / overhead",
  clientPayloadLabel: "Payload",
  clientOverheadLabel: "LC-1 overhead",
  clientPayloadHint: "Effective bytes forwarded for this client since process start: downlink to the client, uplink from the client.",
  clientOverheadHint: "Authenticated LC-1 record bytes for this client minus effective payload since process start. Outer carrier and TLS overhead are not included.",
  colEnrolled: "Enrolled",
  colActions: "Actions",
  statusOnline: "Online",
  statusOffline: "Offline",
  statusPaused: "Paused",
  statusExpired: "Expired",
  accessSettings: "Access settings",
  accessUnlimited: "Unlimited",
  accessOneSession: "1 session",
  accessSessionCount: "{count} sessions",
  accessNoExpiry: "No expiry",
  accessUntil: "Until {time}",
  accessExpiredAt: "Expired {time}",
  accessTitle: "Access limits",
  accessDesc: "Control how many sessions “{name}” may keep open, when it stops being accepted, and how much payload it may transfer.",
  accessCurrent: "{online} open now",
  accessLimitLabel: "Concurrent session limit",
  accessLimitPlaceholder: "Unlimited (0–64)",
  accessLimitHint: "Enter a whole number from 0 to 64. Leave blank or enter 0 for unlimited. When lowering the limit, the newest excess sessions are closed first.",
  accessExpiryLabel: "Access expires",
  accessExpiryHint: "Entered and shown in this browser’s local time, stored as UTC. Leave blank for no expiry. An expiry stops access as soon as it passes, even if you set it in the past.",
  accessPolicyNote: "Saving starts enforcement immediately. Lowering the session limit closes the newest excess sessions first; an expiry closes sessions once due. Raising a limit, extending or clearing expiry, pausing, renaming or rotating never revokes an established session. A rate change takes effect live and resets that identity’s rate bucket; clearing the rate removes its cap. Limits apply to authenticated sessions, not verified device hardware.",
  accessInvalidLimit: "Enter a whole number from 0 to 64, or leave blank for unlimited.",
  accessInvalidExpiry: "Enter a valid expiry date and time, or leave it blank.",
  accessSave: "Apply access limits",
  accessSaving: "Applying…",
  accessFailed: "Access limits could not be updated.",
  accessQuotaLabel: "Payload quota (GiB)",
  accessQuotaPlaceholder: "Unlimited",
  accessQuotaHint: "Cumulative application payload actually delivered upstream and downstream since the last reset. Leave blank or enter 0 for unlimited; otherwise enter GiB with up to six decimal places. The ceiling is 1,048,576 GiB. This is a soft budget, not exact billing: the write that crosses it is allowed to finish, so a TCP read or UDP datagram may overshoot, and a crash can lose the latest uncommitted usage.",
  accessQuotaInvalid: "Enter a GiB amount from 0 to 1,048,576 with up to six decimal places, or leave it blank for unlimited.",
  accessQuotaUsage: "Metered payload",
  accessQuotaUnlimited: "No quota configured",
  accessQuotaExhausted: "Quota reached",
  accessQuotaRemaining: "{amount} remaining",
  accessQuotaOver: "{amount} over quota",
  accessQuotaReset: "Reset usage",
  accessQuotaResetting: "Resetting…",
  accessQuotaResetOnline: "Close every session before resetting usage.",
  accessQuotaResetFailed: "Usage could not be reset. No counter change was applied.",
  accessQuotaResetHint: "Clears only this quota counter. Lifetime transport telemetry is kept.",
  accessQuotaMeter: "Payload quota used",
  accessRateLabel: "Payload rate cap (MiB/s)",
  accessRatePlaceholder: "Unlimited",
  accessRateHint: "Aggregate application payload transmitted by the relay for this identity in both directions and across all active transports. Leave blank or enter 0 for unlimited; otherwise enter MiB/s with up to six decimal places, up to 1,048,576 MiB/s (1 TiB/s). A token bucket smooths streams in small writes and permits short bursts. One atomic UDP datagram can exceed the bucket and later writes wait for it. LC-1 records, control frames and TLS/transport overhead are not capped, and the actual throughput is also bounded by the link.",
  accessRateInvalid: "Enter a rate from 0 to 1,048,576 MiB/s with up to six decimal places, or leave it blank for unlimited.",
  clientRateLabel: "Rate cap",
  clientRateHint: "Current server-side aggregate payload rate limit for this identity. Applied live to all active sessions and transports; rate caps are separate from the cumulative quota.",
  clientQuotaLabel: "Quota",
  toggleEnable: "Enable client",
  toggleDisable: "Disable client",
  downloadBundle: "Download bundle",
  rotate: "Rotate identity",
  delete: "Delete client",
  upload: "Upload",
  download: "Download",
  neverConnected: "No sessions yet",
  lastSeen: "Last seen {time}",
  createTitle: "Issue a new identity",
  createDesc: "Give this client a recognizable name. The relay generates its Ed25519 key pair and unique client ID.",
  nameLabel: "Display name",
  namePlaceholder: "e.g. Studio laptop",
  nameRequired: "Enter a name of 1–48 characters.",
  cancel: "Cancel",
  createSubmit: "Generate identity",
  creating: "Generating…",
  createFailed: "The client could not be created.",
  issuedTitle: "Identity ready.",
  rotatedTitle: "Identity rotated.",
  issuedDesc: "Download the configuration bundle now and keep it somewhere safe. Anyone holding client.key can connect as this client.",
  clientIdLabel: "Client ID",
  seedLabel: "Private key seed",
  downloadZip: "Download .zip bundle",
  downloading: "Preparing bundle…",
  done: "Done",
  bundleFailed: "The bundle could not be downloaded.",
  toggleFailed: "The client status could not be changed.",
  rotateTitle: "Rotate this identity?",
  rotateDesc: "Issue a new key pair and client ID for “{name}”. The old identity will be rejected for new sessions.",
  rotateDetail: "Devices using the previous bundle must be updated. Rotating again immediately would invalidate the newest bundle.",
  rotateSubmit: "Rotate & reissue",
  rotating: "Rotating…",
  rotateFailed: "The identity could not be rotated.",
  deleteTitle: "Revoke this client?",
  deleteDesc: "Delete “{name}” permanently. Its identity will be rejected for new sessions and this cannot be undone.",
  deleteSubmit: "Delete permanently",
  deleting: "Deleting…",
  deleteFailed: "The client could not be deleted.",
  refresh: "Refresh",
  guideEyebrow: "CLIENT ONBOARDING",
  guideTitle: "Three steps to private access.",
  guideDesc: "Each client bundle is a portable folder containing its configuration, private key and this relay's trust anchor.",
  guideStep1Title: "Download a bundle",
  guideStep1Desc: "Open Clients and choose Download bundle for an enabled identity. Save the .zip somewhere only you can read it.",
  guideStep2Title: "Start the local proxy",
  guideStep2Desc: "Extract the archive, then run the lc client from that folder. It opens a SOCKS5 listener on 127.0.0.1:1080 by default.",
  guideStep3Title: "Point your apps at SOCKS5",
  guideStep3Desc: "Configure compatible apps to use local SOCKS5 at 127.0.0.1:1080. DNS names can be resolved through the relay.",
  guideCopy: "Copy command",
  bundleContents: "Inside every bundle",
  bundleClientJson: "Listener, relay URL, server identity and client ID.",
  bundleClientKey: "The one secret that proves this device's identity.",
  bundleCa: "TLS trust anchor for the self-signed relay certificate.",
  securityTitle: "Operational notes",
  security1: "Disabling, deleting or rotating blocks new sessions immediately. Expiry dates and lowered session limits also close affected sessions promptly; increasing access never revokes an established session.",
  security2: "Keep the dashboard bound to loopback and reach it through an SSH tunnel.",
  security3: "Back up the relay data directory. It contains the identity material needed to restore this node.",
  backOverview: "Back to overview",
  errorGeneric: "Something went wrong. Please try again.",
  errorUnauthorized: "Your session expired. Sign in again to continue.",
  networkError: "Cannot reach the relay. Check that lcd is running."
  ,retry: "Retry"
  ,clearFilters: "Clear filters"
  ,live: "LIVE"
  ,transportTitle: "Carrier & TLS fingerprint"
  ,transportDesc: "Choose how authenticated LC-1 records are wrapped on the wire. The inner protocol, client identity and replay controls stay the same."
  ,transportLive: "{mode} live"
  ,transportMode: "Outer carrier"
  ,transportModeHttpsDesc: "HTTP/2 over TLS 1.3, one POST stream per session"
  ,transportModeGrpcDesc: "Binary gRPC-style message frames over HTTP/2"
  ,transportModeWsDesc: "Masked RFC 6455 binary frames over WSS"
  ,transportModeHttpupgradeDesc: "Raw stream after HTTP/1.1 101 Switching Protocols"
  ,transportModeQuicDesc: "One LC-1 session per QUIC/UDP stream, TLS 1.3 with a pinned relay certificate"
  ,transportFingerprint: "TLS client fingerprint"
  ,transportFingerprintHint: "Browser profiles shape the ClientHello with uTLS; Go uses standard crypto/tls. The relay terminates ordinary TLS 1.3."
  ,transportQuicFingerprintHint: "QUIC always uses Go's TLS 1.3 stack with the dedicated lc-quic-v1 ALPN. Browser uTLS profiles apply only to TCP carriers."
  ,transportHybridPQ: "Hybrid post-quantum outer key exchange · Experimental"
  ,transportHybridPQHint: "Requires the Go TLS stack on both ends and applies only to new TLS 1.3 handshakes; browser uTLS profiles cannot enforce it. X25519MLKEM768 is the only key-exchange group and session tickets are disabled. Certificates and client authentication remain classical. The inner handshake is controlled separately. Re-download client bundles."
  ,transportInnerHybridPQ: "Hybrid post-quantum inner handshake · Experimental"
  ,transportInnerHybridPQHint: "Both ends must enable this separately. It replaces the classic LC-1 key exchange with ephemeral X25519 + ML-KEM-768, using Ed25519 authentication and AES-256-GCM traffic keys derived from both shared secrets. No classical LC-1 fallback. Works with every carrier and fingerprint, independently of outer TLS. Not ML-DSA signatures or a fully post-quantum, independently audited protocol. Existing sessions stay on their original handshake; download fresh bundles and update both ends before reconnecting."
  ,transportPath: "Ingress path"
  ,transportPathHint: "Must start with / and be unique. No spaces, query string or fragment."
  ,transportApply: "Apply carrier"
  ,transportApplying: "Switching carrier…"
  ,transportApplied: "Transport settings applied. Existing TCP carriers keep their sessions. Enabling, disabling or changing the QUIC packet envelope closes old QUIC sessions; download fresh bundles and reconnect. Switching the inner hybrid handshake affects only new inner handshakes; existing sessions stay open, and both ends must be updated before reconnecting. Traffic shaping profile and parameter changes apply only to newly established sessions."
  ,transportInvalid: "Enter a valid carrier, fingerprint and ingress path."
  ,transportFailed: "The relay rejected this carrier update."
  ,quicPacketTitle: "QUIC packet envelope · Experimental"
  ,quicPacketDesc: "Optional outer UDP transformation before quic-go accepts packets. The lc legacy AEAD profile encrypts each datagram and adds random 0–3 byte padding. Native Salamander uses an 8-byte random salt and an XOR mask, with no authentication or padding. Neither replaces the pinned TLS 1.3 certificate or LC-1 identity authentication."
  ,quicPacketEnvelope: "Packet envelope"
  ,quicPacketNone: "None — ordinary QUIC/UDP"
  ,quicPacketSalamander: "Salamander AEAD (lc legacy)"
  ,quicPacketNativeSalamander: "Salamander native (salt XOR)"
  ,quicPacketEnvelopeHint: "The legacy AEAD profile is lc-specific. The native profile reproduces upstream Salamander's obfuscator format at the packet layer. Neither makes lc a complete Hysteria or sing-box client, and neither claims resistance to active traffic analysis."
  ,quicPacketPassword: "Packet shared secret"
  ,quicPacketPasswordPlaceholder: "16–128 bytes; use a password manager"
  ,quicPacketPasswordHint: "BLAKE2b derives a ChaCha20-Poly1305 key; surrounding whitespace is trimmed. Fresh bundles and authenticated panel APIs carry this secret. Changing the envelope or secret closes existing QUIC sessions; re-download bundles and reconnect."
  ,quicPacketInvalid: "Enter a QUIC packet shared secret of 16–128 UTF-8 bytes, excluding surrounding whitespace."
  ,quicNativePacketPasswordPlaceholder: "4–1024 bytes; shared PSK on both peers"
  ,quicNativePacketPasswordHint: "BLAKE2b-256(PSK || 8-byte salt) masks the QUIC datagram by XOR and adds 8 bytes. There is no authentication tag or random padding: wrong-key or corrupted packets are left for QUIC TLS to reject. Surrounding whitespace is trimmed; bundles and authenticated panel APIs carry this PSK. Changing the profile or PSK closes existing QUIC sessions; re-download bundles and reconnect."
  ,quicNativePacketInvalid: "Enter a native Salamander PSK of 4–1024 UTF-8 bytes after trimming surrounding whitespace."
  ,quicNativeDatagrams: "Native QUIC datagrams for SOCKS5 UDP · Experimental"
  ,quicNativeDatagramsHint: "Opt in on both server and client. UDP payloads use unreliable RFC 9221 datagrams instead of reliable LC-1 records; TCP and other traffic stay on the reliable session. Oversized or lost UDP packets are dropped, not retransmitted. TCP streams and control messages still require an updated client. Native datagrams are not yet available in the Windows/Android TUN apps or third-party clients. Takes effect on new connections."
  ,quicDatagramJitter: "Native datagram send jitter (ms) · Experimental"
  ,quicDatagramJitterHint: "0 disables this sender-local delay. With native datagrams enabled, 1–500 makes each outbound native message draw a fresh CSPRNG-derived delay from 0 through that many milliseconds, inclusive, and wait before sending. All fragments and redundant copies of one message share the single delay; each later message is sampled independently. If the OS CSPRNG read fails, the existing helper returns zero delay without error. The receiver needs no matching jitter setting, only compatible native-datagram support and enablement; the wire bytes and delivery guarantees do not change. Older binaries reject this config field when loading a config, so reset it to 0 before rolling back. This can add latency, does not alter QUIC acknowledgements or congestion control, and does not hide outer packets, reliable streams, direction, packet counts or timing; it is not a traffic-analysis guarantee. Takes effect on new connections."
  ,quicJitterInvalid: "Native datagram jitter must be 0 (off) or a whole number from 1–500 ms, with native QUIC datagrams enabled."
  ,quicDatagramFragmentSize: "Native datagram fragment size limit (bytes)"
  ,quicDatagramFragmentHint: "0 keeps each message in one datagram. 128–1200 opts in on this peer to splitting LC1D messages larger than this wire limit into independently addressed LC1F fragments; both peers need it enabled and the size is not negotiated. Each fragment has 16 bytes of header and is still unreliable: losing any fragment drops the whole message, and large messages become more loss-sensitive. Experimental lc-specific framing, not Gecko."
  ,quicFragmentInvalid: "Use whole-number fragment wire limits of 0 (off) or 128–1200 bytes."
  ,quicDatagramRedundancy: "Copies per LC1F fragment · Experimental"
  ,quicRedundancyOne: "1 copy (default)"
  ,quicRedundancyTwo: "2 copies (+1 redundant)"
  ,quicRedundancyThree: "3 copies (+2 redundant)"
  ,quicRedundancyHint: "Send 1–3 identical LC1F datagrams for each fragment. Extra copies only tolerate isolated loss: there is no acknowledgement or retransmission, losing every copy still drops the whole message, and traffic accounting counts every copy actually sent. The receiver suppresses recently completed or repeated message ids for 5 seconds (up to 256 ids); late copies after that window have no exactly-once guarantee. Peers need not use the same setting. Default 1 copy preserves prior behaviour; this is experimental lc redundancy, not Gecko."
  ,quicRedundancyInvalid: "Copies per fragment must be 1, 2, or 3; extra copies require an enabled 128–1200 byte fragment limit."
  ,quicDatagramPadding: "Fixed-length native datagram padding · Experimental"
  ,quicDatagramPaddingHint: "When enabled, every outbound native datagram is wrapped in LC1P and zero-padded to exactly the fragment limit, which must be 134–1200 bytes. LC1P adds a 6-byte header, so only messages up to limit−6 bytes stay unfragmented. Each redundant copy is padded too, and accounting counts actual wire bytes. Enable padding on each peer that should send or accept LC1P: a padding-disabled receiver drops LC1P, while an enabled receiver still accepts plain LC1D/LC1F from a peer with padding off. This deterministic padding only reduces native datagram length variation: it does not hide outer QUIC/ACK traffic, reliable streams, direction, timing or packet counts, and is not a traffic-analysis guarantee. Takes effect on new connections."
  ,quicPaddingInvalid: "Fixed-length padding requires an enabled native datagram fragment limit of 134–1200 bytes (LC1P adds a 6-byte header)."
  ,quicDatagramFEC: "Single-erasure XOR parity frame · Experimental"
  ,quicDatagramFECHint: "When enabled, each fragmented native message sends one LC1E parity frame after all LC1F data fragments and their redundant copies. A receiver that also enables this field can reconstruct one missing data fragment within the existing 5-second, 32-message reassembly window, then run the normal LC1D checks. It requires native QUIC datagrams and a non-zero fragment size limit on both peers that should send or recover LC1E; unfragmented messages never carry a parity frame. There is no negotiation, acknowledgement, retransmission, multi-fragment erasure code or arrival guarantee; the parity frame itself is counted in record traffic. Older binaries reject this config field when loading a config, so clear it before rolling back. Takes effect on new connections."
  ,quicFECInvalid: "Single-erasure XOR parity requires enabled native QUIC datagrams and a non-zero fragment size limit."
  ,transportUnsaved: "Unsaved carrier changes"
  ,transportUsageTitle: "Sessions & traffic since process start"
  ,transportAccepted: "accepted"
  ,transportActive: "active"
  ,transportPayloadMetric: "Payload"
  ,transportOverheadMetric: "LC-1 overhead"
  ,transportAccountingHint: "LC-1 record totals, not outer-carrier bytes. Downlink ↓ is sent to clients; uplink ↑ is received from them. Restarting or upgrading resets these counters."
  ,shapingTitle: "Traffic shaping"
  ,shapingDesc: "Optional randomization stays inside the authenticated LC-1 records and TLS carrier. It does not change the server pin or add a new transport."
  ,shapingProfile: "Shaping profile"
  ,shapingProfileLegacy: "Legacy — prior record format"
  ,shapingProfileBrowser: "Browser — randomized shaping defaults"
  ,shapingProfileHint: "New lc init configurations use Browser, which enables authenticated CHAFF, write jitter, idle chaff bursts and opening padding together. Both peers must support this profile; it is a static parameter set, not a traffic-analysis guarantee. Legacy keeps the older wire behavior and requires the three browser-only fields to stay 0. Changes apply to new sessions; re-download bundles."
  ,shapingJitter: "Record write jitter (ms) · Experimental"
  ,shapingJitterHint: "Browser only. Each real frame waits a fresh CSPRNG-sampled delay from 0 through this many milliseconds before it is encrypted and written. Use 1–500; the relay replaces 0 with the Browser default of 4. Requires peers that recognize the browser profile. Adds tail latency and does not hide outer-carrier or active timing."
  ,shapingChaffBurst: "Idle cover burst (frames) · Experimental"
  ,shapingChaffBurstHint: "Browser only. Each idle-cover event sends 1 through this many authenticated CHAFF records. Use 1–16; the relay replaces 0 with the Browser default of 3. CHAFF consumes real bandwidth and record overhead; it does not hide active bursts or direction."
  ,shapingOpeningPadding: "Opening CHAFF records · Experimental"
  ,shapingOpeningPaddingHint: "Browser only. Before the first non-CHAFF frame in each direction, send this many authenticated CHAFF records with random lengths. Use 1–8; the relay replaces 0 with the Browser default of 3. The receiver must recognize the browser CHAFF profile."
  ,shapingPadding: "Random record padding (blocks)"
  ,shapingPaddingHint: "0–64 extra 256-byte blocks chosen afresh for each record. In Legacy, 0 keeps prior record sizes. In Browser, 0 is replaced by the default of 12 and valid explicit values are 1–64. Higher values consume more bandwidth and are readable by older peers."
  ,shapingCover: "Idle cover interval (ms)"
  ,shapingCoverHint: "In Legacy, 0 disables cover traffic. 100–60000 sends a random authenticated fill record only after an idle gap of 100 ms–60 s. In Browser, 0 is replaced by the default of 1800 and valid explicit values are 100–60000. Both directions need lc v2.4+ with cover enabled; this hides neither active volume nor all timing patterns."
  ,shapingInvalid: "Use whole-number padding from 0 to 64 blocks and an idle cover interval of 0 or 100–60000 ms."
  ,shapingBrowserInvalid: "The Browser profile requires padding_blocks 1–64, idle cover 100–60000 ms, jitter 1–500 ms, chaff bursts 1–16 frames and opening padding 1–8 frames. Zero cannot disable an individual Browser parameter; switch to Legacy or use a non-zero value."
  ,transportNote: "Only lc clients speak these profiles. LC-1 is lc's own authenticated protocol, not native Xray, Hysteria, sing-box or WireGuard compatibility; the QUIC carrier is LC-1 over QUIC, not HTTP/3. The optional UDP envelope is experimental lc packet camouflage, not a native Hysteria/Salamander implementation."
  ,notificationsTitle: "Lifecycle webhooks"
  ,notificationsDesc: "Deliver control-plane events to an HTTPS endpoint you control. Events enter a bounded background queue and never block dashboard changes."
  ,notificationsDeliveryOn: "DELIVERY ENABLED"
  ,notificationsDeliveryOff: "DELIVERY OFF"
  ,notificationsEnable: "Enable webhook delivery"
  ,notificationsEnableHintOn: "Queued events are delivered in order by one background worker."
  ,notificationsEnableHintOff: "No events are sent while delivery is off. Turn it on after saving a destination."
  ,notificationsUrl: "Webhook URL"
  ,notificationsUrlHint: "HTTPS to a public Internet host only. The full URL is write-only and never returned; leave blank to keep the stored destination. Use a non-sensitive path and rotate any token you paste here."
  ,notificationsUrlPlaceholderConfigured: "Leave blank to keep the stored URL"
  ,notificationsUrlPlaceholderNew: "https://hooks.example.com/…"
  ,notificationsSave: "Save notification settings"
  ,notificationsSaving: "Saving…"
  ,notificationsSaved: "Notification settings saved."
  ,notificationsUnsaved: "Unsaved notification changes"
  ,notificationsTest: "Send test event"
  ,notificationsTesting: "Queueing test…"
  ,notificationsTestQueued: "Test event queued. Delivery continues in the background."
  ,notificationsClear: "Remove URL"
  ,notificationsClearing: "Removing…"
  ,notificationsCleared: "Webhook destination and signing key removed; delivery disabled."
  ,notificationsInvalidUrl: "Enter an HTTPS webhook URL for a public Internet destination."
  ,notificationsFailed: "The notification update was rejected."
  ,notificationsLoadFailed: "Could not load notification status."
  ,notificationsEndpoint: "Destination"
  ,notificationsNoEndpoint: "No destination configured"
  ,notificationsDelivered: "Delivered"
  ,notificationsQueued: "Queued"
  ,notificationsFailedCount: "Failed"
  ,notificationsDropped: "Dropped"
  ,notificationsLastSuccess: "Last delivery"
  ,notificationsLastAttempt: "Last attempt"
  ,notificationsLastError: "Last error"
  ,notificationsNever: "Not yet"
  ,notificationsSigning: "HMAC-SHA256 signing key"
  ,notificationsSigningHint: "Optional. 32–256 bytes after trimming outer whitespace, without control characters. Write-only and stored in panel.json; leave blank to keep the saved key. When set, each attempt carries X-LC-Timestamp and X-LC-Signature: v1=<hex>."
  ,notificationsSigningPlaceholderConfigured: "Signing key configured — leave blank to keep it"
  ,notificationsSigningPlaceholderNew: "Optional 32+ byte signing key"
  ,notificationsSigningRemove: "Remove signing key"
  ,notificationsSigningRemoving: "Removing key…"
  ,notificationsSigningRemoved: "Signing key removed. Destination and delivery setting preserved."
  ,notificationsSignatureOn: "HMAC-SHA256 signing configured"
  ,notificationsSignatureOff: "Unsigned (default)"
  ,notificationsNote: "Lifecycle-only payloads contain IDs, display names, flags and transport settings — never private keys, seeds, passwords, traffic or the full webhook URL. Transient failures are retried; after the final attempt the event is dropped. The queue is in memory and does not survive restart. Payloads are unsigned by default. With a key, signed requests include a timestamp and HMAC over the timestamp and exact body; this is not a replay-proof delivery protocol."
  ,username: "Operator name"
  ,usernamePlaceholder: "Administrator or operator name"
  ,usernameHint: "Leave blank to use the built-in primary administrator."
  ,viewerRole: "Read-only operator"
  ,viewerNoticeTitle: "Read-only access"
  ,viewerNoticeDesc: "Your account can inspect the relay, clients and traffic. Endpoint credentials, transport settings, notifications and client changes are restricted to administrators."
  ,viewerReadOnly: "Read only"
  ,navOperators: "Operators"
  ,operatorsEyebrow: "IDENTITY & ACCESS"
  ,operatorsTitle: "Operators"
  ,operatorsDesc: "Give each person their own named account. Administrators manage the relay; viewers can inspect it without changing credentials or configuration."
  ,operatorsNew: "New operator"
  ,operatorsRoleAdmin: "Administrator"
  ,operatorsRoleViewer: "Viewer"
  ,operatorsAdminHint: "Full control: clients, endpoint credentials, transport, notifications and operator accounts."
  ,operatorsViewerHint: "Read-only: overview, client inventory and traffic. Cannot see connection credentials or change settings."
  ,operatorsEmptyTitle: "No named operators yet"
  ,operatorsEmptyDesc: "The built-in primary administrator can still sign in. Create named accounts to share access without sharing the root password."
  ,operatorsColIdentity: "Operator"
  ,operatorsColRole: "Access"
  ,operatorsColStatus: "Status"
  ,operatorsColCreated: "Created"
  ,operatorsEnabled: "Active"
  ,operatorsDisabled: "Disabled"
  ,operatorsYou: "You"
  ,operatorsDisableAria: "Disable {name}"
  ,operatorsEnableAria: "Enable {name}"
  ,operatorsSelfToggle: "You cannot disable the account you are signed in with."
  ,operatorsSelfDelete: "You cannot delete the account you are signed in with."
  ,operatorsEdit: "Edit operator"
  ,operatorsDelete: "Delete operator"
  ,operatorsNameTaken: "That display name is already in use. Choose a different one."
  ,operatorsPasswordRule: "Use a password between 10 and 128 characters."
  ,operatorsNameReserved: "That name is reserved for the built-in primary administrator."
  ,operatorsInvalidName: "That display name or account update is not valid."
  ,operatorsCreateFailed: "Could not create the operator. Please try again."
  ,operatorsUpdateFailed: "Could not update the operator. Please try again."
  ,operatorsDeleteFailed: "Could not delete the operator. Please try again."
  ,operatorsEditTitle: "Edit operator"
  ,operatorsCreateTitle: "Create an operator"
  ,operatorsEditDesc: "Change this operator's identity, access role or password."
  ,operatorsCreateDesc: "Create a separate sign-in for a person who needs access to this relay."
  ,operatorsNameLabel: "Display name"
  ,operatorsNamePlaceholder: "For example, Operations · Lin"
  ,operatorsNameHint: "Names are unique regardless of case. Admin, administrator, root and the primary administrator name are reserved."
  ,operatorsRoleLabel: "Access role"
  ,operatorsRoleViewerOption: "Viewer — read-only access"
  ,operatorsRoleAdminOption: "Administrator — full control"
  ,operatorsNewPasswordLabel: "New password"
  ,operatorsPasswordLabel: "Password"
  ,operatorsPasswordKeep: "Leave blank to keep the current password"
  ,operatorsPasswordPlaceholder: "At least 10 characters"
  ,operatorsPasswordEditHint: "Optional. Supply and confirm a new password to replace the current one."
  ,operatorsPasswordHint: "Use 10–128 characters. A unique password is stored as an independent Argon2id hash."
  ,operatorsConfirmLabel: "Confirm password"
  ,operatorsConfirmPlaceholder: "Repeat the password"
  ,operatorsRevokeNote: "Any saved change to an account revokes all of its existing sessions. Disabled and deleted accounts are signed out immediately."
  ,operatorsEditingSelf: "You are editing your own account. Saving signs you out everywhere; sign in again with your new credentials."
  ,operatorsNameRequired: "Enter a display name."
  ,operatorsPasswordMismatch: "The passwords do not match."
  ,operatorsSaving: "Saving…"
  ,operatorsCreating: "Creating…"
  ,operatorsSave: "Save changes"
  ,operatorsCreateSubmit: "Create operator"
  ,operatorsDeleteTitle: "Delete this operator?"
  ,operatorsDeleteDesc: "Delete {name}? This cannot be undone."
  ,operatorsDeleteNote: "The account is removed immediately and all of its active sessions are revoked. Client keys and relay configuration are not affected."
  ,operatorsDeleting: "Deleting…"
  ,operatorsDeleteSubmit: "Delete operator"
  ,operatorsTOTP: "Two-factor authentication"
  ,operatorsTOTPBadge: "2FA"
  ,operatorsTOTPBeginTitle: "Add two-factor authentication"
  ,operatorsTOTPBeginDesc: "Require {name} to present a time-based code from an authenticator app in addition to the password."
  ,operatorsTOTPBeginNote: "The password stays required. The built-in primary administrator never uses this factor."
  ,operatorsTOTPBegin: "Generate setup key"
  ,operatorsTOTPGenerating: "Generating…"
  ,operatorsTOTPSetupTitle: "Enter this setup key in your authenticator"
  ,operatorsTOTPSetupDesc: "Add the account to an authenticator app, then confirm with the current 6-digit code."
  ,operatorsTOTPSecretLabel: "Setup key"
  ,operatorsTOTPURILabel: "Provisioning URI"
  ,operatorsTOTPCodeLabel: "Verification code"
  ,operatorsTOTPCodePlaceholder: "6-digit code"
  ,operatorsTOTPConfirm: "Confirm and enable"
  ,operatorsTOTPConfirming: "Confirming…"
  ,operatorsTOTPSecretOnce: "Shown once. Store it in your authenticator before confirming."
  ,operatorsTOTPEnabledTitle: "Two-factor authentication is on"
  ,operatorsTOTPEnabledDesc: "{name} must supply a time-based code at every sign-in."
  ,operatorsTOTPDisableNote: "Turning this off revokes all of this account's sessions and returns it to password-only sign-in."
  ,operatorsTOTPDisable: "Turn off two-factor"
  ,operatorsTOTPDisabling: "Turning off…"
  ,operatorsTOTPInvalidCode: "That code was not accepted. Check your authenticator's clock and try again."
  ,operatorsTOTPConflict: "The two-factor state changed. Close this dialog and try again."
  ,operatorsTOTPBeginFailed: "Could not start two-factor enrolment. Please try again."
  ,operatorsTOTPConfirmFailed: "Could not confirm two-factor authentication. Please try again."
  ,operatorsTOTPDisableFailed: "Could not turn off two-factor authentication. Please try again."
  ,operatorsTOTPRecoveryTitle: "Save your recovery codes"
  ,operatorsTOTPRecoveryDesc: "If {name} cannot use the authenticator, each code below signs in once."
  ,operatorsTOTPRecoveryCount: "{count} one-time codes"
  ,operatorsTOTPRecoveryCopyAll: "Copy all codes"
  ,operatorsTOTPRecoveryOnce: "Shown once only. These codes are stored hashed, never in plain text, and each one works a single time."
  ,operatorsTOTPRecoverySaved: "I have saved these codes"
  ,operatorsTOTPRecoveryClose: "Done"
  ,operatorsTOTPRecoveryRemaining: "{remaining} unused recovery codes remain"
  ,operatorsTOTPRecoveryRegenerateNote: "Regenerating replaces all unused codes immediately. Existing sessions and the authenticator keep working."
  ,operatorsTOTPRecoveryRegenerate: "Regenerate recovery codes"
  ,operatorsTOTPRecoveryRegenerating: "Regenerating…"
  ,operatorsTOTPRecoveryRegenerateFailed: "Could not regenerate recovery codes. Please try again."
  ,operatorsTOTPSelfNote: "You are changing your own two-factor state. Confirming or turning it off revokes your sessions and returns you to sign-in; regenerating recovery codes keeps your current session."
  ,navAudit: "Audit trail"
  ,auditEyebrow: "GOVERNANCE & ACCOUNTABILITY"
  ,auditTitle: "Audit trail"
  ,auditDesc: "Review recent successful administrator changes to clients, transport, notifications and operator access, alongside bounded administrator sign-in outcomes."
  ,auditGuideTitle: "A bounded record of administrator changes"
  ,auditGuideDesc: "Each successful change records its time, actor, action and request target. Reads and rejected or unapplied changes are not mutation events. Request bodies, passwords, keys and webhook destinations are not part of the record."
  ,auditOverviewLabel: "Audit trail at a glance"
  ,auditTotalLabel: "Recorded changes"
  ,auditTotalHint: "Successful mutations since auditing was enabled; retained across restarts."
  ,auditRetainedLabel: "Available here"
  ,auditRetainedHint: "Records shown below, newest first."
  ,auditCapacityLabel: "History capacity"
  ,auditCapacityHint: "Oldest records are dropped when the window fills; sequence numbers are not reused."
  ,auditOrderNote: "Newest first · timestamps use this browser's local time"
  ,auditCaveat: "Operational metadata only — not tamper-evident storage or a billing ledger. If the audit write fails, the API returns 500 when the change may already have been applied; retrying a non-idempotent operation can repeat its effect."
  ,auditEmptyTitle: "No recorded changes yet"
  ,auditEmptyDesc: "Successful administrator changes will appear here with their actor, time and request target. Reads and rejected changes are not recorded here; sign-in outcomes appear separately below."
  ,auditLoadFailed: "Could not load the audit trail."
  ,auditTableLabel: "Recorded administrator changes"
  ,auditColSequence: "Sequence"
  ,auditColTime: "Time"
  ,auditColActor: "Actor"
  ,auditColAction: "Action"
  ,auditColRequest: "Request"
  ,auditBuiltIn: "Built-in account"
  ,auditActionClientCreate: "Create client"
  ,auditActionClientUpdate: "Update client"
  ,auditActionClientDelete: "Delete client"
  ,auditActionClientRotate: "Rotate client credentials"
  ,auditActionClientResetTraffic: "Reset traffic usage"
  ,auditActionTransportUpdate: "Update transport"
  ,auditActionNotificationsUpdate: "Update notifications"
  ,auditActionNotificationsTest: "Send test event"
  ,auditActionOperatorCreate: "Create operator"
  ,auditActionOperatorUpdate: "Update operator"
  ,auditActionOperatorDelete: "Delete operator"
  ,auditActionOperatorTOTPBegin: "Start two-factor enrolment"
  ,auditActionOperatorTOTPConfirm: "Enable two-factor authentication"
  ,auditActionOperatorTOTPRecoveryRegenerate: "Regenerate two-factor recovery codes"
  ,auditActionOperatorTOTPDisable: "Disable two-factor authentication"
  ,authAuditTitle: "Administrator sign-in outcomes"
  ,authAuditDesc: "Successful and failed administrator sign-ins are recorded in a separate bounded window. Passwords, cookies, request bodies and network addresses are never stored."
  ,authAuditOverviewLabel: "Sign-in outcomes at a glance"
  ,authAuditTotalLabel: "Recorded attempts"
  ,authAuditTotalHint: "Sign-in outcomes since this window was enabled; retained across restarts."
  ,authAuditRetainedLabel: "Available here"
  ,authAuditRetainedHint: "Sign-in outcomes shown below, newest first."
  ,authAuditCapacityLabel: "Outcome capacity"
  ,authAuditCapacityHint: "Oldest outcomes are dropped when full. This window never evicts the change trail."
  ,authAuditEmptyTitle: "No sign-in outcomes recorded yet"
  ,authAuditEmptyDesc: "Administrator sign-in successes and failures will appear here. Signing out is not recorded."
  ,authAuditTableLabel: "Recorded administrator sign-in outcomes"
  ,authAuditColSequence: "Sequence"
  ,authAuditColTime: "Time"
  ,authAuditColOutcome: "Outcome"
  ,authAuditColAccount: "Account attempted"
  ,authAuditColRole: "Role"
  ,authAuditColRequest: "Request"
  ,authAuditOutcomeSuccess: "Succeeded"
  ,authAuditOutcomeFailure: "Failed"
  ,authAuditOrderNote: "Newest first · timestamps use this browser's local time"
  ,authAuditCaveat: "Operational metadata only — not tamper-evident storage or an intrusion-detection verdict. Unauthenticated callers can generate entries in this bounded window; it is not a rate limiter or alerting system."
} as const;

export type MessageKey = keyof typeof en;

const zh: Record<MessageKey, string> = {
  tagline: "私有接入基础设施",
  loading: "正在建立安全视图…",
  language: "EN",
  setupEyebrow: "首次启动",
  setupTitle: "创建你的控制平面。",
  setupDesc: "为此 LC Relay 实例设置管理员密码。密码在节点上经过加盐哈希，绝不以明文保存。",
  loginEyebrow: "控制平面",
  loginTitle: "欢迎回来。",
  loginDesc: "解锁 LC Relay 控制台，管理客户端身份并查看实时会话遥测。",
  password: "管理员密码",
  passwordPlaceholder: "输入你的密码",
  passwordHint: "10–128 个字符。建议使用长口令或密码管理器。",
  confirmPassword: "确认密码",
  confirmPlaceholder: "再次输入密码",
  mismatch: "两次输入的密码不一致。",
  tooShort: "密码至少需要 10 个字符。",
  setupSubmit: "初始化控制台",
  setupBusy: "正在创建控制平面…",
  loginSubmit: "解锁控制台",
  loginBusy: "正在解锁…",
  invalidLogin: "密码不正确，请重试。",
  setupFailed: "无法初始化控制平面。",
  loginFailed: "暂时无法登录。",
  loginThrottled: "失败次数过多，请稍后再试。",
  totpCode: "动态验证码",
  totpPlaceholder: "6 位动态码（如已启用）",
  totpHint: "仅当该命名账户启用两步验证时才需要填写。",
  totpRequired: "请输入该账户当前的动态验证码。",
  totpInvalid: "动态验证码未通过。",
  recoveryCode: "恢复码",
  recoveryPlaceholder: "XXXXX-XXXXX",
  recoveryHint: "无法使用验证器应用时，可改用一枚尚未使用的恢复码；每枚恢复码只能使用一次。",
  recoveryUse: "改用恢复码",
  recoveryUseTotp: "改用动态验证码",
  recoveryRequired: "请输入该账户尚未使用的恢复码。",
  recoveryInvalid: "恢复码未通过或已被使用。",
  setupNoteTitle: "安静地管理私有接入。",
  setupNote1: "Ed25519 身份密钥在你的节点本地生成。",
  setupNote2: "流量封装在单条 TLS 1.3 流中传输。",
  setupNote3: "管理员会话采用 HttpOnly 与 SameSite-Strict。",
  showPassword: "显示密码",
  hidePassword: "隐藏密码",
  navOverview: "总览",
  navClients: "客户端",
  navGuide: "接入指南",
  navWorkspace: "工作区",
  navSystem: "系统",
  relayMode: "中继控制台",
  signOut: "退出登录",
  footerRole: "管理员",
  footNote: "LC Relay · 私有连接，源于设计",
  overviewEyebrow: "实时控制平面",
  overviewTitle: "一眼掌握中继状态。",
  overviewDesc: "查看此 LC Relay 节点的实时健康状态、接入端点与身份遥测。",
  relayOnline: "中继在线",
  activeSessions: "活跃会话",
  enabledClients: "已启用客户端",
  ofEnrolled: "共登记 {total} 个",
  delivered: "实际有效载荷 · 发往客户端",
  received: "实际有效载荷 · 来自客户端",
  sinceRestart: "自本进程启动以来",
  trafficLedgerTitle: "有效载荷与协议开销",
  trafficLedgerBadge: "LC-1 计量",
  trafficToClients: "发往客户端 · 下行",
  trafficFromClients: "来自客户端 · 上行",
  trafficPayload: "实际有效载荷",
  trafficOverhead: "LC-1 封装开销",
  trafficRecord: "认证记录字节",
  trafficPayloadHint: "SOCKS5 会话与目标之间实际转发的有效字节数。",
  trafficOverheadHint: "认证记录字节减去有效载荷，包含 LC-1 认证与握手、帧头、认证标签、填充、控制记录和空闲覆盖；绝不计入有效载荷。",
  trafficOuterHint: "记录字节只统计到外层传输的边界。TLS、TCP/UDP、HTTP/2、WebSocket、gRPC 消息、HTTP Upgrade 和 QUIC 分帧均不在此账本内。",
  trafficWindowNote: "计数窗口从中继进程启动的 {time} 开始。重启或升级会开启新的零起点窗口；这些计数只驻留中继内存，不是持久化流量历史。",
  endpointTitle: "中继端点",
  endpointDesc: "此节点的连接信息。路径与端口属于私有部署参数。",
  publicHost: "公网主机",
  relayListen: "中继监听",
  streamPath: "加密路径",
  serverIdentity: "服务端身份",
  certFingerprint: "证书 SHA-256",
  copy: "复制",
  copied: "已复制",
  endpointNote: "客户端会在配置包中自动获得这些参数。私钥只能通过已认证的配置包下载接口获取。",
  fabricTitle: "为融入背景而设计。",
  fabricDesc: "每个会话是一条双向认证的 TLS 1.3 流。线上表现如同普通 HTTPS 交换，无效探测只会收到平静的掩护响应。",
  fabricPoint1: "线上不传输明文凭证",
  fabricPoint2: "短时效签名外层票据",
  fabricPoint3: "重放保护与前向保密",
  runtimeTitle: "运行信息",
  runtimeUptime: "已运行",
  runtimeProfile: "部署档位",
  profileRoot: "Root 协助服务化",
  profileRootless: "无 Root 用户态",
  runtimeVersion: "中继版本",
  runtimeCommit: "构建提交",
  quickTitle: "快速上手",
  quickDesc: "三步让新设备上线。",
  quickAction: "管理客户端",
  quickStep1: "签发一个客户端身份",
  quickStep2: "下载它的 .zip 配置包",
  quickStep3: "用附带的配置运行 lc client",
  clientsEyebrow: "身份保险库",
  clientsTitle: "客户端身份",
  clientsDesc: "签发、暂停、轮换与吊销设备身份。设置会话上限和到期时间，持续控制访问权限。",
  newClient: "新建客户端",
  searchPlaceholder: "按名称或身份 ID 搜索…",
  allClients: "全部",
  activeClients: "已启用",
  pausedClients: "已暂停",
  emptyTitle: "还没有客户端身份",
  emptyDesc: "创建第一个客户端身份，系统会为它生成可直接运行的配置包。",
  emptyFilterTitle: "没有匹配项",
  emptyFilterDesc: "换一个关键词或筛选条件试试。",
  createFirst: "创建首个客户端",
  colIdentity: "身份",
  colStatus: "状态",
  colTraffic: "有效载荷 / 开销",
  clientPayloadLabel: "有效载荷",
  clientOverheadLabel: "LC-1 开销",
  clientPayloadHint: "自进程启动以来为该客户端实际转发的有效字节：下行发往客户端，上行来自客户端。",
  clientOverheadHint: "自进程启动以来该客户端的认证 LC-1 记录字节减去有效载荷；不含外层传输与 TLS 开销。",
  colEnrolled: "登记时间",
  colActions: "操作",
  statusOnline: "在线",
  statusOffline: "离线",
  statusPaused: "已暂停",
  statusExpired: "已过期",
  accessSettings: "访问设置",
  accessUnlimited: "不限",
  accessOneSession: "1 个会话",
  accessSessionCount: "{count} 个会话",
  accessNoExpiry: "无到期时间",
  accessUntil: "至 {time}",
  accessExpiredAt: "已于 {time} 过期",
  accessTitle: "访问限制",
  accessDesc: "控制“{name}”可同时保持的会话数、何时停止被接受，以及可传输的有效载荷量。",
  accessCurrent: "当前 {online} 个进行中",
  accessLimitLabel: "并发会话上限",
  accessLimitPlaceholder: "不限（0–64）",
  accessLimitHint: "请输入 0 到 64 的整数。留空或填 0 表示不限。调低上限时，最新建立的超额会话会先被关闭。",
  accessExpiryLabel: "访问到期时间",
  accessExpiryHint: "按此浏览器的本地时间输入和显示，以 UTC 保存。留空表示无到期时间。到达到期时间立即停止访问；填写过去的时间会立即生效。",
  accessPolicyNote: "保存后立即开始执行。调低会话上限会先关闭最新建立的超额会话；到期后会关闭相关会话。提高上限、延长或清除到期时间、暂停、重命名或轮换均不会撤销已有会话。速率变更会立即生效并重置该身份的令牌桶；清除速率即取消限速。该限制针对已认证会话，而非经核验的设备硬件。",
  accessInvalidLimit: "请输入 0 到 64 的整数；留空表示不限。",
  accessInvalidExpiry: "请输入有效的到期日期和时间，或留空。",
  accessSave: "应用访问限制",
  accessSaving: "正在应用…",
  accessFailed: "无法更新访问限制。",
  accessQuotaLabel: "有效载荷配额（GiB）",
  accessQuotaPlaceholder: "不限",
  accessQuotaHint: "自上次重置以来，实际送达的上行与下行应用有效载荷之和。留空或填 0 表示不限；否则以 GiB 输入，最多六位小数，上限 1,048,576 GiB。这是软预算而非精确计费：越过上限的那次写入会先完成，因此一个 TCP 读取块或 UDP 报文可能略微超出；进程崩溃也可能丢失尚未写入磁盘的用量。",
  accessQuotaInvalid: "请输入 0 到 1,048,576 之间的 GiB 数值，最多六位小数；留空表示不限。",
  accessQuotaUsage: "已计量有效载荷",
  accessQuotaUnlimited: "未配置配额",
  accessQuotaExhausted: "配额已用尽",
  accessQuotaRemaining: "剩余 {amount}",
  accessQuotaOver: "超出配额 {amount}",
  accessQuotaReset: "重置用量",
  accessQuotaResetting: "正在重置…",
  accessQuotaResetOnline: "请先关闭该客户端的全部会话，再重置用量。",
  accessQuotaResetFailed: "无法重置用量，计数未更改。",
  accessQuotaResetHint: "仅清除此配额计数器，不丢弃传输层的生命周期遥测。",
  accessQuotaMeter: "已用有效载荷配额",
  accessRateLabel: "有效载荷速率上限（MiB/s）",
  accessRatePlaceholder: "不限",
  accessRateHint: "此身份由中继实际传输的应用有效载荷总量，上下行合并计算，并在全部传输方式及该身份的所有活跃会话之间共享。留空或填 0 表示不限；否则以 MiB/s 输入，最多六位小数，上限 1,048,576 MiB/s（1 TiB/s）。令牌桶将流式写入切成小块平滑发送，允许短时突发；单个不可拆分的 UDP 报文可能超出桶容量，之后的写入会等待这笔欠额偿还。LC-1 记录、控制帧及 TLS/外层传输开销不计入限速，实测吞吐还受链路条件限制。",
  accessRateInvalid: "请输入 0 到 1,048,576 MiB/s 之间的速率，最多六位小数；留空表示不限。",
  clientRateLabel: "速率上限",
  clientRateHint: "该身份当前的服务端应用有效载荷聚合限速，对所有既有会话和传输方式实时生效；限速与累计配额相互独立。",
  clientQuotaLabel: "配额",
  toggleEnable: "启用客户端",
  toggleDisable: "禁用客户端",
  downloadBundle: "下载配置包",
  rotate: "轮换身份",
  delete: "删除客户端",
  upload: "上行",
  download: "下行",
  neverConnected: "尚无会话",
  lastSeen: "最近活动 {time}",
  createTitle: "签发新身份",
  createDesc: "给这个客户端起个容易辨认的名称。中继会为它生成 Ed25519 密钥对和唯一的客户端 ID。",
  nameLabel: "显示名称",
  namePlaceholder: "例如：工作室笔记本",
  nameRequired: "请输入 1–48 个字符的名称。",
  cancel: "取消",
  createSubmit: "生成身份",
  creating: "正在生成…",
  createFailed: "无法创建客户端。",
  issuedTitle: "身份已就绪。",
  rotatedTitle: "身份已轮换。",
  issuedDesc: "请立即下载配置包并妥善保管。任何持有 client.key 的人都可以该客户端身份连接。",
  clientIdLabel: "客户端 ID",
  seedLabel: "私钥种子",
  downloadZip: "下载 .zip 配置包",
  downloading: "正在准备配置包…",
  done: "完成",
  bundleFailed: "无法下载配置包。",
  toggleFailed: "无法更改客户端状态。",
  rotateTitle: "轮换此身份？",
  rotateDesc: "为“{name}”签发新的密钥对和客户端 ID，旧身份将被新会话拒绝。",
  rotateDetail: "使用旧配置包的设备必须更新。如立即再次轮换，最新配置包也会失效。",
  rotateSubmit: "轮换并重新签发",
  rotating: "正在轮换…",
  rotateFailed: "无法轮换该身份。",
  deleteTitle: "吊销此客户端？",
  deleteDesc: "永久删除“{name}”。其身份将被新会话拒绝，此操作不可撤销。",
  deleteSubmit: "永久删除",
  deleting: "正在删除…",
  deleteFailed: "无法删除客户端。",
  refresh: "刷新",
  guideEyebrow: "客户端接入",
  guideTitle: "三步开启私有访问。",
  guideDesc: "每个客户端配置包是一个可携带的目录，包含配置、私钥以及本中继的信任锚。",
  guideStep1Title: "下载配置包",
  guideStep1Desc: "打开“客户端”，为已启用的身份选择“下载配置包”。把 .zip 保存到只有你能读取的位置。",
  guideStep2Title: "启动本地代理",
  guideStep2Desc: "解压后在该目录运行 lc client。默认会在 127.0.0.1:1080 打开 SOCKS5 监听端口。",
  guideStep3Title: "让应用连接 SOCKS5",
  guideStep3Desc: "将兼容的应用配置为使用本地 SOCKS5 127.0.0.1:1080，域名可由中继端解析。",
  guideCopy: "复制命令",
  bundleContents: "配置包内含",
  bundleClientJson: "监听地址、中继 URL、服务端公钥与客户端 ID。",
  bundleClientKey: "证明这台设备身份的唯一机密。",
  bundleCa: "用于验证自签中继证书的 TLS 信任锚。",
  securityTitle: "运维提示",
  security1: "禁用、删除或轮换会立即阻止新会话。到期时间和调低后的会话上限也会及时关闭受影响的会话；放宽访问权限永远不会撤销已有会话。",
  security2: "控制台默认只监听回环地址，请通过 SSH 隧道访问。",
  security3: "备份节点数据目录，其中包含恢复此节点所需的身份材料。",
  backOverview: "返回总览",
  errorGeneric: "出了点问题，请重试。",
  errorUnauthorized: "会话已过期，请重新登录后继续。",
  networkError: "无法连接中继，请确认 lcd 正在运行。"
  ,retry: "重试"
  ,clearFilters: "清除筛选"
  ,live: "实时"
  ,transportTitle: "外层传输与 TLS 指纹"
  ,transportDesc: "选择如何在本机客户端与中继之间封装已认证的 LC-1 记录。内层协议、客户端身份与防重放校验保持不变。"
  ,transportLive: "{mode} 运行中"
  ,transportMode: "外层传输"
  ,transportModeHttpsDesc: "TLS 1.3 上的 HTTP/2，每个会话一条 POST 流"
  ,transportModeGrpcDesc: "HTTP/2 上的二进制 gRPC 风格消息帧"
  ,transportModeWsDesc: "WSS 上带掩码的 RFC 6455 二进制帧"
  ,transportModeHttpupgradeDesc: "HTTP/1.1 101 Switching Protocols 后的原始双向流"
  ,transportModeQuicDesc: "QUIC/UDP 流上承载一条 LC-1 会话，TLS 1.3 固定校验证书中继"
  ,transportFingerprint: "TLS 客户端指纹"
  ,transportFingerprintHint: "浏览器档使用 uTLS 调整 ClientHello；Go 档使用标准 crypto/tls。服务端始终是普通 TLS 1.3。"
  ,transportQuicFingerprintHint: "QUIC 始终使用 Go 的 TLS 1.3 栈和专用 lc-quic-v1 ALPN；浏览器 uTLS 指纹仅适用于 TCP 载体。"
  ,transportHybridPQ: "外层 TLS 混合后量子密钥交换 · 实验性"
  ,transportHybridPQHint: "两端均须使用 Go TLS 栈，仅对新的 TLS 1.3 握手生效；浏览器 uTLS 指纹无法强制执行。仅允许 X25519MLKEM768 密钥交换组并禁用会话票据；证书与客户端认证仍为经典算法，内层握手另行控制。请重新下载客户端配置包。"
  ,transportInnerHybridPQ: "内层混合后量子握手 · 实验性"
  ,transportInnerHybridPQHint: "两端均须单独开启。用临时 X25519 + ML-KEM-768 替换经典 LC-1 密钥交换，认证仍为 Ed25519，流量密钥由两个共享秘密共同派生并使用 AES-256-GCM。不回退到经典 LC-1。适用于所有载体与指纹，独立于外层 TLS。不是 ML-DSA 签名，也不是完整后量子或经独立审计的协议。现有会话保持原握手；请重新下载配置包，更新两端后再连接。"
  ,transportPath: "入口路径"
  ,transportPathHint: "必须以 / 开头且保持唯一，不能包含空格、查询串或片段。"
  ,transportApply: "应用传输配置"
  ,transportApplying: "正在切换传输…"
  ,transportApplied: "传输与整形配置已生效。已有 TCP 会话保持原载体；启用、关闭或更改 QUIC 包信封会关闭旧 QUIC 会话，请为客户端重新下载配置包并重连。切换内层混合握手只影响新的内层握手，现有会话保持开启；须更新两端后再重连。整形档位与参数改动仅对之后建立的新会话生效。"
  ,transportInvalid: "请选择有效的传输模式、指纹及以 / 开头的入口路径。"
  ,transportFailed: "中继拒绝了此次传输配置更新。"
  ,quicPacketTitle: "QUIC 包信封 · 实验性"
  ,quicPacketDesc: "在 quic-go 接收之前，为每个 UDP 数据报可选地添加一层外部变换。lc 旧版 AEAD 配置会加密数据报并追加随机 0–3 字节填充；原生 Salamander 配置使用 8 字节随机盐和 XOR 掩码，不提供认证或填充。两者都不替代固定校验的 TLS 1.3 证书与 LC-1 身份认证。"
  ,quicPacketEnvelope: "包信封"
  ,quicPacketNone: "无 — 普通 QUIC/UDP"
  ,quicPacketSalamander: "Salamander AEAD（lc 旧版）"
  ,quicPacketNativeSalamander: "Salamander 原生（盐值 XOR）"
  ,quicPacketEnvelopeHint: "旧版 AEAD 配置是 lc 自有格式。原生配置在数据报层复现上游 Salamander 的混淆器格式。两者都不能让 lc 成为完整的 Hysteria 或 sing-box 客户端，也不宣称能抵抗主动流量分析。"
  ,quicPacketPassword: "包层共享密钥"
  ,quicPacketPasswordPlaceholder: "16–128 字节；建议用密码管理器生成"
  ,quicPacketPasswordHint: "由 BLAKE2b 派生 ChaCha20-Poly1305 密钥，首尾空白会被去除。新下载的配置包与已认证面板 API 会包含此密钥；启用、关闭或更换密钥会中断旧 QUIC 会话，请重新下载配置并重连。"
  ,quicPacketInvalid: "请输入去除首尾空白后为 16–128 个 UTF-8 字节的 QUIC 包层共享密钥。"
  ,quicNativePacketPasswordPlaceholder: "4–1024 字节；两端共享的 PSK"
  ,quicNativePacketPasswordHint: "BLAKE2b-256(PSK || 8 字节盐) 生成循环 XOR 掩码，每个数据报增加 8 字节，无认证标签或随机填充：错误密钥或损坏的包留给 QUIC TLS 拒绝。首尾空白会被去除；配置包与已认证面板 API 会携带此 PSK。更改配置或 PSK 会关闭现有 QUIC 会话，请重新下载配置包并重连。"
  ,quicNativePacketInvalid: "请输入去除首尾空白后为 4–1024 个 UTF-8 字节的原生 Salamander PSK。"
  ,quicNativeDatagrams: "SOCKS5 UDP 使用原生 QUIC 数据报 · 实验性"
  ,quicNativeDatagramsHint: "需在服务端和客户端同时开启。UDP 载荷改用不可靠的 RFC 9221 数据报，不再走可靠重传的 LC-1 记录；TCP 和其他流量仍留在可靠会话上。超出路径 MTU 或丢失的 UDP 包会被丢弃、不重传。控制消息和 TCP 流仍需新版 lc 客户端；Windows/Android TUN 和第三方客户端尚未支持原生数据报。仅对新连接生效。"
  ,quicDatagramJitter: "原生数据报发送抖动（毫秒）· 实验性"
  ,quicDatagramJitterHint: "0 表示关闭本端发送前延迟。启用原生数据报后可设为 1–500：每条出站原生消息都用系统 CSPRNG 重新抽取一个从 0 到所设毫秒数（含端点）的延迟，等待后再发送。同一条消息的所有分片与冗余副本共享这一次延迟，之后每条消息独立抽样。若系统 CSPRNG 读取失败，既有辅助函数返回零延迟且不报错。接收端无需相同的抖动设置，但仍须支持并启用原生数据报；线上字节与投递保证均不变。旧版二进制载入配置时会拒绝此新字段，回退前请先设为 0。这会增加延迟，不改变 QUIC 确认或拥塞控制，也不隐藏外层数据包、可靠流、方向、包数量或时序，不构成抗流量分析保证。仅对新连接生效。"
  ,quicJitterInvalid: "原生数据报抖动须为 0（关闭）或 1–500 的整数毫秒，并且必须启用原生 QUIC 数据报。"
  ,quicDatagramFragmentSize: "原生数据报分片线上限（字节）"
  ,quicDatagramFragmentHint: "0 表示每条消息仍放在单个数据报中。128–1200 表示本端启用实验分片：超过此线上限的 LC1D 消息拆成独立寻址的 LC1F 分片，两端都须启用，且不协商阈值。每片增加 16 字节头，仍为不可靠投递：丢失任意一片即丢弃整条消息，大消息更易受丢包影响。这是 lc 自有分帧，不是 Gecko。"
  ,quicFragmentInvalid: "请输入整数分片线上限：0 表示关闭，或 128–1200 字节。"
  ,quicDatagramRedundancy: "每个 LC1F 分片的发送份数 · 实验性"
  ,quicRedundancyOne: "1 份（默认）"
  ,quicRedundancyTwo: "2 份（+1 冗余）"
  ,quicRedundancyThree: "3 份（+2 冗余）"
  ,quicRedundancyHint: "每个分片连续发送 1–3 份相同的 LC1F 数据报。额外副本仅提高对孤立丢包的容忍度：不确认送达、不重传，丢失全部副本仍会丢弃整条消息，流量统计按实际发送的每份副本计。接收端在 5 秒窗口内忽略最近完成或重复的 message id（最多记录 256 条），窗口之后的迟到副本不具备恰好一次保证。两端无需相同设置。默认 1 份保持旧行为；这是 lc 自有实验冗余，不是 Gecko。"
  ,quicRedundancyInvalid: "每个分片的发送份数须为 1、2 或 3；只有启用 128–1200 字节分片时才能增加冗余副本。"
  ,quicDatagramPadding: "原生数据报固定长度填充 · 实验性"
  ,quicDatagramPaddingHint: "启用后，每个出站原生数据报都封装为 LC1P，并以零填充至恰好等于分片上限的长度；该上限须为 134–1200 字节。LC1P 增加 6 字节头，因此只有不超过上限减 6 字节的消息保持未分片。每份冗余副本同样填充，流量统计按实际线上字节计。需要发送或接受 LC1P 的每一端都须自行启用填充：禁用端丢弃 LC1P，而启用端仍接受未启用填充的对端发来的普通 LC1D/LC1F。这种确定性填充只减少原生数据报的长度差异，不隐藏外层 QUIC/ACK 流量、可靠流、方向、时序或包数量，也不构成抗流量分析保证。仅对新连接生效。"
  ,quicPaddingInvalid: "固定长度填充要求启用 134–1200 字节的原生数据报分片上限（LC1P 增加 6 字节头）。"
  ,quicDatagramFEC: "单擦除异或校验帧 · 实验性"
  ,quicDatagramFECHint: "启用后，每条已分片的原生消息都会在全部 LC1F 数据片及其冗余副本之后发送一帧 LC1E。自行启用此字段的接收端可在现有 5 秒、32 条未完成消息的重组窗口内补回恰好一个缺失数据片，再走原有 LC1D 校验。发送或恢复 LC1E 的对端都须启用原生 QUIC 数据报与非零分片上限；未分片的小消息不携带校验帧。本档没有协商、确认、重传、多片纠删码或到达保证，校验帧本身也计入记录流量。旧版二进制载入配置时会拒绝此字段，回退前请先关闭。仅对新连接生效。"
  ,quicFECInvalid: "单擦除异或校验要求启用原生 QUIC 数据报并设置非零的分片线上限。"
  ,transportUnsaved: "传输设置有未应用的更改"
  ,transportUsageTitle: "会话与流量 · 自进程启动"
  ,transportAccepted: "已接受"
  ,transportActive: "活跃"
  ,transportPayloadMetric: "有效载荷"
  ,transportOverheadMetric: "LC-1 开销"
  ,transportAccountingHint: "按 LC-1 记录统计，不含外层传输字节。下行 ↓ 发往客户端，上行 ↑ 来自客户端；重启或升级后计数归零。"
  ,shapingTitle: "流量整形"
  ,shapingDesc: "可选随机化只在已认证的 LC-1 记录和现有 TLS 载体内部生效，不改变中继公钥固定，也不引入新的外层协议。"
  ,shapingProfile: "整形档位"
  ,shapingProfileLegacy: "Legacy — 旧版记录格式"
  ,shapingProfileBrowser: "Browser — 默认随机整形"
  ,shapingProfileHint: "新生成的 lc init 配置使用 Browser 档，同时启用认证 CHAFF、发送前抖动、空闲掩护突发与开场填充。两端都须支持该档位；它是一组静态参数，不是抗流量分析保证。Legacy 保留旧版线上行为，并要求仅限 Browser 的三个字段保持为 0。改动只对新会话生效；请重新下载客户端配置包。"
  ,shapingJitter: "记录发送前抖动（毫秒）· 实验性"
  ,shapingJitterHint: "仅 Browser 档。每条真实帧在加密写出前，都用系统 CSPRNG 重新抽取一个从 0 到所设毫秒数（含端点）的延迟并等待。可填 1–500；填 0 时中继会改用 Browser 默认值 4。对端须识别 browser 档位。这会增加尾延迟，不隐藏外层载体或活跃时序。"
  ,shapingChaffBurst: "空闲掩护突发帧数 · 实验性"
  ,shapingChaffBurstHint: "仅 Browser 档。每次空闲掩护事件发送 1 至所设数量的认证 CHAFF 记录。可填 1–16；填 0 时中继会改用 Browser 默认值 3。CHAFF 会消耗真实带宽并计入记录开销，不隐藏活跃突发或方向。"
  ,shapingOpeningPadding: "开场 CHAFF 记录数 · 实验性"
  ,shapingOpeningPaddingHint: "仅 Browser 档。每个方向在首个非 CHAFF 帧之前，先发送所设数量的认证 CHAFF 记录，载荷长度随机。可填 1–8；填 0 时中继会改用 Browser 默认值 3。接收端须识别 browser 档的 CHAFF 行为。"
  ,shapingPadding: "每记录随机填充（块）"
  ,shapingPaddingHint: "为每条记录重新随机选择额外 0–64 个 256 字节块。Legacy 档中 0 保持旧版记录长度；Browser 档中 0 会被替换为默认值 12，显式值须为 1–64。调高会增加带宽消耗，旧客户端仍可读取加长后的记录。"
  ,shapingCover: "空闲覆盖间隔（毫秒）"
  ,shapingCoverHint: "Legacy 档中 0 表示关闭。100–60000 表示仅在空闲 100 毫秒至 60 秒后发送随机认证填充记录。Browser 档中 0 会被替换为默认值 1800，显式值须为 100–60000。双向都需启用且使用 lc v2.4+；它不能隐藏活跃流量体积或全部时序特征。"
  ,shapingInvalid: "随机填充须为 0–64 的整数块；空闲覆盖须为 0 或 100–60000 毫秒的整数。"
  ,shapingBrowserInvalid: "Browser 档要求随机填充为 1–64 的整数块、空闲覆盖为 100–60000 毫秒、抖动为 1–500 毫秒、空闲掩护突发为 1–16 帧、开场填充为 1–8 帧。Browser 档中填 0 不会单独关闭某项，只会改用默认值；请改用非零值或切换到 Legacy。"
  ,transportNote: "这些档位仅由 lc 客户端实现。LC-1 是 lc 自有认证协议，并非 Xray、Hysteria、sing-box 或 WireGuard 的原生协议；QUIC 档是 QUIC 上的 LC-1，并非 HTTP/3。可选 UDP 包信封是实验性 lc 包伪装，并非原生 Hysteria/Salamander 实现。"
  ,notificationsTitle: "生命周期 Webhook"
  ,notificationsDesc: "将控制平面事件投递到由你控制的 HTTPS 端点。事件进入有界后台队列，绝不阻塞控制台操作。"
  ,notificationsDeliveryOn: "投递已启用"
  ,notificationsDeliveryOff: "投递已关闭"
  ,notificationsEnable: "启用 Webhook 投递"
  ,notificationsEnableHintOn: "已入队事件由单个后台工作线程按顺序投递。"
  ,notificationsEnableHintOff: "投递关闭期间不会发送任何事件；请先保存目标地址再启用。"
  ,notificationsUrl: "Webhook 地址"
  ,notificationsUrlHint: "仅支持公网 HTTPS 主机。完整地址只写不读，绝不会回显；留空表示保留已存地址。建议使用不含敏感信息的占位路径，并定期轮换粘贴到这里的令牌。"
  ,notificationsUrlPlaceholderConfigured: "留空以保留已存地址"
  ,notificationsUrlPlaceholderNew: "https://hooks.example.com/…"
  ,notificationsSave: "保存通知设置"
  ,notificationsSaving: "正在保存…"
  ,notificationsSaved: "通知设置已保存。"
  ,notificationsUnsaved: "通知设置有未保存的更改"
  ,notificationsTest: "发送测试事件"
  ,notificationsTesting: "正在入队测试…"
  ,notificationsTestQueued: "测试事件已入队，将继续在后台投递。"
  ,notificationsClear: "移除地址"
  ,notificationsClearing: "正在移除…"
  ,notificationsCleared: "Webhook 地址与签名密钥已移除，投递已关闭。"
  ,notificationsInvalidUrl: "请输入指向公网目标的 HTTPS Webhook 地址。"
  ,notificationsFailed: "通知设置更新被拒绝。"
  ,notificationsLoadFailed: "无法读取通知状态。"
  ,notificationsEndpoint: "目标地址"
  ,notificationsNoEndpoint: "尚未配置目标"
  ,notificationsDelivered: "已送达"
  ,notificationsQueued: "已入队"
  ,notificationsFailedCount: "失败"
  ,notificationsDropped: "已丢弃"
  ,notificationsLastSuccess: "最近送达"
  ,notificationsLastAttempt: "最近尝试"
  ,notificationsLastError: "最近错误"
  ,notificationsNever: "暂无"
  ,notificationsSigning: "HMAC-SHA256 签名密钥"
  ,notificationsSigningHint: "可选。去除首尾空白后为 32–256 字节，且不含控制字符。只写不读并保存在 panel.json；留空保留已存密钥。配置后每次尝试附带 X-LC-Timestamp 与 X-LC-Signature: v1=<十六进制>。"
  ,notificationsSigningPlaceholderConfigured: "已配置签名密钥，留空保留"
  ,notificationsSigningPlaceholderNew: "可选，至少 32 字节的签名密钥"
  ,notificationsSigningRemove: "移除签名密钥"
  ,notificationsSigningRemoving: "正在移除密钥…"
  ,notificationsSigningRemoved: "签名密钥已移除；目标地址与投递设置保留。"
  ,notificationsSignatureOn: "已配置 HMAC-SHA256 签名"
  ,notificationsSignatureOff: "未签名（默认）"
  ,notificationsNote: "负载仅含生命周期元数据：ID、显示名称、开关状态与传输设置；绝不包含私钥、种子、密码、流量内容或完整 Webhook 地址。瞬时故障会重试，最后一次尝试失败后事件被丢弃。队列仅驻留内存，重启后不保留未投递事件。默认不签名；配置密钥后，每次尝试附带时间戳与覆盖时间戳和精确请求体的 HMAC。这不是防重放的投递协议。"
  ,username: "运维账户名"
  ,usernamePlaceholder: "管理员或命名运维账户"
  ,usernameHint: "留空即可使用内置主管理员账户。"
  ,viewerRole: "只读运维账户"
  ,viewerNoticeTitle: "当前为只读访问"
  ,viewerNoticeDesc: "你的账户可以查看中继状态、客户端清单与流量统计。接入凭据、传输设置、通知与客户端变更仅管理员可用。"
  ,viewerReadOnly: "只读"
  ,navOperators: "运维账户"
  ,operatorsEyebrow: "身份与访问"
  ,operatorsTitle: "运维账户"
  ,operatorsDesc: "为每位成员分配独立的命名账户。管理员可管理中继；只读成员可以查看状态，但不能接触接入凭据或修改配置。"
  ,operatorsNew: "新建运维账户"
  ,operatorsRoleAdmin: "管理员"
  ,operatorsRoleViewer: "只读成员"
  ,operatorsAdminHint: "完整控制权限：客户端、接入凭据、传输、通知及运维账户管理。"
  ,operatorsViewerHint: "只读权限：可查看概览、客户端与流量统计，不能查看连接凭据或修改设置。"
  ,operatorsEmptyTitle: "尚未创建命名运维账户"
  ,operatorsEmptyDesc: "内置主管理员仍可正常登录。为成员创建独立账户，无需共享主管理员密码。"
  ,operatorsColIdentity: "成员"
  ,operatorsColRole: "访问角色"
  ,operatorsColStatus: "状态"
  ,operatorsColCreated: "创建时间"
  ,operatorsEnabled: "已启用"
  ,operatorsDisabled: "已停用"
  ,operatorsYou: "当前账户"
  ,operatorsDisableAria: "停用 {name}"
  ,operatorsEnableAria: "启用 {name}"
  ,operatorsSelfToggle: "不能停用当前正在使用的账户。"
  ,operatorsSelfDelete: "不能删除当前正在使用的账户。"
  ,operatorsEdit: "编辑运维账户"
  ,operatorsDelete: "删除运维账户"
  ,operatorsNameTaken: "该显示名称已被使用，请换一个名称。"
  ,operatorsPasswordRule: "密码长度须为 10 到 128 个字符。"
  ,operatorsNameReserved: "该名称保留给内置主管理员，不能用于命名账户。"
  ,operatorsInvalidName: "显示名称或账户更新内容无效。"
  ,operatorsCreateFailed: "创建运维账户失败，请重试。"
  ,operatorsUpdateFailed: "更新运维账户失败，请重试。"
  ,operatorsDeleteFailed: "删除运维账户失败，请重试。"
  ,operatorsEditTitle: "编辑运维账户"
  ,operatorsCreateTitle: "新建运维账户"
  ,operatorsEditDesc: "修改该成员的显示名称、访问角色或密码。"
  ,operatorsCreateDesc: "为需要访问本中继的成员创建独立登录身份。"
  ,operatorsNameLabel: "显示名称"
  ,operatorsNamePlaceholder: "例如：运维 · 林"
  ,operatorsNameHint: "名称不区分大小写且必须唯一；admin、administrator、root 与主管理员名称均保留。"
  ,operatorsRoleLabel: "访问角色"
  ,operatorsRoleViewerOption: "只读成员 — 只能查看"
  ,operatorsRoleAdminOption: "管理员 — 完整控制"
  ,operatorsNewPasswordLabel: "新密码"
  ,operatorsPasswordLabel: "密码"
  ,operatorsPasswordKeep: "留空则保留当前密码"
  ,operatorsPasswordPlaceholder: "至少 10 个字符"
  ,operatorsPasswordEditHint: "可选。填写并确认新密码即可替换当前密码。"
  ,operatorsPasswordHint: "长度为 10–128 个字符；独立密码以 Argon2id 哈希保存。"
  ,operatorsConfirmLabel: "确认密码"
  ,operatorsConfirmPlaceholder: "再次输入密码"
  ,operatorsRevokeNote: "账户的任何有效变更都会撤销它的全部现有会话；停用或删除后立即退出登录。"
  ,operatorsEditingSelf: "你正在编辑自己的账户。保存后所有设备都会退出登录，请使用新凭据重新登录。"
  ,operatorsNameRequired: "请输入显示名称。"
  ,operatorsPasswordMismatch: "两次输入的密码不一致。"
  ,operatorsSaving: "保存中…"
  ,operatorsCreating: "创建中…"
  ,operatorsSave: "保存更改"
  ,operatorsCreateSubmit: "创建运维账户"
  ,operatorsDeleteTitle: "删除此运维账户？"
  ,operatorsDeleteDesc: "确定删除 {name}？此操作无法撤销。"
  ,operatorsDeleteNote: "账户会立即移除，全部活动会话随之失效。客户端密钥和中继配置不会被修改。"
  ,operatorsDeleting: "删除中…"
  ,operatorsDeleteSubmit: "删除运维账户"
  ,operatorsTOTP: "两步验证"
  ,operatorsTOTPBadge: "两步验证"
  ,operatorsTOTPBeginTitle: "添加两步验证"
  ,operatorsTOTPBeginDesc: "要求 {name} 在密码之外，再提供验证器应用生成的一次性动态码。"
  ,operatorsTOTPBeginNote: "密码仍然必需；内置主管理员不使用此因子。"
  ,operatorsTOTPBegin: "生成设置密钥"
  ,operatorsTOTPGenerating: "正在生成…"
  ,operatorsTOTPSetupTitle: "把此设置密钥录入验证器"
  ,operatorsTOTPSetupDesc: "在验证器应用中添加该账户，然后输入当前的 6 位动态码确认。"
  ,operatorsTOTPSecretLabel: "设置密钥"
  ,operatorsTOTPURILabel: "配置链接"
  ,operatorsTOTPCodeLabel: "动态验证码"
  ,operatorsTOTPCodePlaceholder: "6 位动态码"
  ,operatorsTOTPConfirm: "确认并启用"
  ,operatorsTOTPConfirming: "正在确认…"
  ,operatorsTOTPSecretOnce: "只显示一次；请在确认前先录入验证器。"
  ,operatorsTOTPEnabledTitle: "两步验证已启用"
  ,operatorsTOTPEnabledDesc: "{name} 每次登录都需要提供一次性动态码。"
  ,operatorsTOTPDisableNote: "关闭后会撤销该账户的全部会话，并恢复为仅密码登录。"
  ,operatorsTOTPDisable: "关闭两步验证"
  ,operatorsTOTPDisabling: "正在关闭…"
  ,operatorsTOTPInvalidCode: "动态码未通过。请检查验证器时间后重试。"
  ,operatorsTOTPConflict: "两步验证状态已变化。请关闭此对话框后重试。"
  ,operatorsTOTPBeginFailed: "无法开始两步验证登记，请重试。"
  ,operatorsTOTPConfirmFailed: "无法确认两步验证，请重试。"
  ,operatorsTOTPDisableFailed: "无法关闭两步验证，请重试。"
  ,operatorsTOTPRecoveryTitle: "保存恢复码"
  ,operatorsTOTPRecoveryDesc: "{name} 无法使用验证器时，可用下方每枚恢复码分别登录一次。"
  ,operatorsTOTPRecoveryCount: "{count} 枚一次性恢复码"
  ,operatorsTOTPRecoveryCopyAll: "复制全部恢复码"
  ,operatorsTOTPRecoveryOnce: "只显示一次。系统仅保存哈希而非明文，每枚恢复码只能使用一次。"
  ,operatorsTOTPRecoverySaved: "我已保存这些恢复码"
  ,operatorsTOTPRecoveryClose: "完成"
  ,operatorsTOTPRecoveryRemaining: "剩余 {remaining} 枚未使用的恢复码"
  ,operatorsTOTPRecoveryRegenerateNote: "重新生成会立即替换全部未使用的恢复码；当前会话与验证器不受影响。"
  ,operatorsTOTPRecoveryRegenerate: "重新生成恢复码"
  ,operatorsTOTPRecoveryRegenerating: "正在重新生成…"
  ,operatorsTOTPRecoveryRegenerateFailed: "无法重新生成恢复码，请重试。"
  ,operatorsTOTPSelfNote: "你正在修改自己的两步验证。确认启用或关闭都会撤销你的会话并回到登录页；重新生成恢复码不会撤销当前会话。"
  ,navAudit: "操作审计"
  ,auditEyebrow: "治理与问责"
  ,auditTitle: "操作审计"
  ,auditDesc: "查看近期成功的管理员变更，以及独立保存的有界管理员登录结果。"
  ,auditGuideTitle: "有界的操作记录"
  ,auditGuideDesc: "每次成功变更记录其时间、操作者、动作与请求目标。读取请求以及被拒绝或未生效的变更不属于变更审计事件。请求体、密码、密钥与 Webhook 目标不在记录中。"
  ,auditOverviewLabel: "操作审计概览"
  ,auditTotalLabel: "累计记录"
  ,auditTotalHint: "启用审计以来成功变更的总数，重启后保留。"
  ,auditRetainedLabel: "当前可查阅"
  ,auditRetainedHint: "下方展示的记录数，最新记录在前。"
  ,auditCapacityLabel: "记录容量"
  ,auditCapacityHint: "写满后淘汰最旧记录，序号不会复用。"
  ,auditOrderNote: "最新记录在前 · 时间按此浏览器的本地时区显示"
  ,auditCaveat: "仅保存操作元数据，不是防篡改存证或计费账本。若审计写入失败，API 会返回 500，但变更可能已经生效；重试非幂等操作可能重复其效果。"
  ,auditEmptyTitle: "暂无操作记录"
  ,auditEmptyDesc: "成功的管理员变更会在这里显示操作者、时间与请求目标。读取请求与被拒绝的变更不会记入此处；登录结果单独显示在下方。"
  ,auditLoadFailed: "无法读取操作审计。"
  ,auditTableLabel: "管理员操作记录"
  ,auditColSequence: "序号"
  ,auditColTime: "时间"
  ,auditColActor: "操作者"
  ,auditColAction: "操作"
  ,auditColRequest: "请求"
  ,auditBuiltIn: "内置账户"
  ,auditActionClientCreate: "创建客户端"
  ,auditActionClientUpdate: "修改客户端"
  ,auditActionClientDelete: "删除客户端"
  ,auditActionClientRotate: "轮换客户端凭据"
  ,auditActionClientResetTraffic: "重置流量用量"
  ,auditActionTransportUpdate: "更新传输配置"
  ,auditActionNotificationsUpdate: "更新通知设置"
  ,auditActionNotificationsTest: "发送测试事件"
  ,auditActionOperatorCreate: "创建运维账户"
  ,auditActionOperatorUpdate: "修改运维账户"
  ,auditActionOperatorDelete: "删除运维账户"
  ,auditActionOperatorTOTPBegin: "开始两步验证登记"
  ,auditActionOperatorTOTPConfirm: "启用两步验证"
  ,auditActionOperatorTOTPRecoveryRegenerate: "重新生成两步验证恢复码"
  ,auditActionOperatorTOTPDisable: "关闭两步验证"
  ,authAuditTitle: "管理员登录结果"
  ,authAuditDesc: "管理员登录的成功与失败记录保存在独立的有界窗口中。系统不会保存密码、Cookie、请求体或网络地址。"
  ,authAuditOverviewLabel: "登录结果概览"
  ,authAuditTotalLabel: "累计尝试"
  ,authAuditTotalHint: "启用此记录以来管理员登录结果的累计次数，重启后保留。"
  ,authAuditRetainedLabel: "当前可查阅"
  ,authAuditRetainedHint: "下方展示的登录结果数，最新记录在前。"
  ,authAuditCapacityLabel: "结果容量"
  ,authAuditCapacityHint: "写满后淘汰最旧的登录结果，此窗口不会淘汰操作变更记录。"
  ,authAuditEmptyTitle: "暂无登录结果"
  ,authAuditEmptyDesc: "管理员登录的成功与失败会在这里显示。退出登录不会记录。"
  ,authAuditTableLabel: "管理员登录结果记录"
  ,authAuditColSequence: "序号"
  ,authAuditColTime: "时间"
  ,authAuditColOutcome: "结果"
  ,authAuditColAccount: "尝试账户"
  ,authAuditColRole: "角色"
  ,authAuditColRequest: "请求"
  ,authAuditOutcomeSuccess: "成功"
  ,authAuditOutcomeFailure: "失败"
  ,authAuditOrderNote: "最新记录在前 · 时间按此浏览器的本地时区显示"
  ,authAuditCaveat: "仅保存操作元数据，不是防篡改存证，也不构成入侵检测结论。未认证的调用者可以在这条有界窗口中产生记录；它不是限流器或告警系统。"
};

export const dictionaries: Record<Locale, Record<MessageKey, string>> = { en, zh };

export function translate(locale: Locale, key: MessageKey, vars?: Record<string, string | number>): string {
  let text: string = dictionaries[locale][key];
  if (vars) {
    for (const [name, value] of Object.entries(vars)) text = text.replaceAll(`{${name}}`, String(value));
  }
  return text;
}
