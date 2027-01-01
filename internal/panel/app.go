package panel

import (
	"crypto/tls"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/LegspCpd/lc/internal/lc"
	"github.com/LegspCpd/lc/internal/notify"
	"github.com/LegspCpd/lc/webui"
)

// App is the management plane plus the in-process relay's runtime dependencies.
type App struct {
	store          *Store
	relay          *lc.Server
	sessions       *sessionManager
	traffic        *trafficTracker
	loginThrottle  *loginThrottle
	opts           Options
	startedAt      time.Time
	certPath       string
	keyPath        string
	tlsConfig      *tls.Config
	panelTLSConfig *tls.Config
	panelTLSReload *panelTLSReloader
	mux            http.Handler
	transportMu    sync.Mutex
	notifyMu       sync.Mutex
	notify         eventNotifier
	now            func() time.Time
}

// eventNotifier is the small boundary between the dashboard lifecycle and
// outbound delivery. Production uses notify.Dispatcher; API tests substitute a
// recorder so they never depend on an external network destination.
type eventNotifier interface {
	Configure(notify.Config)
	Emit(string, map[string]string) bool
	Status() notify.Status
	Close()
}

func newApp(store *Store, relay *lc.Server, opts Options) *App {
	a := &App{
		store:         store,
		relay:         relay,
		sessions:      newSessionManager(),
		traffic:       newTrafficTracker(),
		loginThrottle: newLoginThrottle(opts.LoginThrottleFailures, time.Duration(opts.LoginThrottleSeconds)*time.Second),
		notify:        notify.New(),
		opts:          opts,
		startedAt:     time.Now().UTC(),
	}
	a.traffic.setUsagePersister(a.store.syncTrafficUsage)
	settings := store.snapshot().Notifications
	a.notify.Configure(notify.Config{Enabled: settings.Enabled, URL: settings.URL, SigningSecret: settings.SigningSecret})
	a.traffic.setAccessPolicy(a.store.clientAccessLimits)
	a.mux = a.routes()
	return a
}

// Close stops background notification delivery and any opt-in dashboard TLS
// credential polling. It does not alter persisted settings or relay state and
// is safe to call during process shutdown.
func (a *App) Close() {
	if a.panelTLSReload != nil {
		a.panelTLSReload.Close()
	}
	if a.notify != nil {
		a.notify.Close()
	}
}

// PanelHandler serves the admin UI and /api endpoints.
func (a *App) PanelHandler() http.Handler { return a.mux }

// RelayHandler serves the TLS relay endpoint and its cover responses.
func (a *App) RelayHandler() http.Handler { return a.relay.Handler() }

// TLSConfig returns a defensive copy of the relay TLS configuration.
func (a *App) TLSConfig() *tls.Config { return a.tlsConfig.Clone() }

// relayTLSConfigForClient applies the opt-in hybrid post-quantum key-exchange
// policy to each new relay TLS handshake. base is a private configuration (or
// the HTTP relay base), so its certificate, ALPN list and other settings are
// preserved. Existing TLS and QUIC connections keep their negotiated keys.
func (a *App) relayTLSConfigForClient(base *tls.Config) func(*tls.ClientHelloInfo) (*tls.Config, error) {
	return func(*tls.ClientHelloInfo) (*tls.Config, error) {
		if a == nil || a.store == nil || base == nil || !a.store.snapshot().Transport.TLSHybridPQ {
			return nil, nil
		}
		cfg := base.Clone()
		cfg.GetConfigForClient = nil
		if err := lc.RequireHybridPQOuterTLS(cfg); err != nil {
			return nil, err
		}
		return cfg, nil
	}
}

// relayQUICTLSConfig returns the QUIC-specific TLS base. Binding the policy
// to this private base preserves the QUIC-only ALPN when the callback returns
// a restricted configuration. lc.ListenQUIC clones it without removing the
// callback, so the persisted policy also reaches a restarted listener.
func (a *App) relayQUICTLSConfig() *tls.Config {
	if a == nil || a.tlsConfig == nil {
		return nil
	}
	base := a.tlsConfig.Clone()
	base.NextProtos = []string{lc.QUICALPN}
	base.GetConfigForClient = a.relayTLSConfigForClient(base)
	return base
}

// PanelTLSConfig returns a defensive copy of the optional dashboard TLS
// configuration. A nil result means the HTTPS listener is disabled. Serving
// this configuration never changes the relay's ALPN or certificate choice.
func (a *App) PanelTLSConfig() *tls.Config {
	if a == nil || a.panelTLSConfig == nil {
		return nil
	}
	if a.panelTLSReload != nil {
		return a.panelTLSReload.serverConfig()
	}
	return a.panelTLSConfig.Clone()
}

// RelayListen returns the persisted public relay listen address.
func (a *App) RelayListen() string { return a.store.snapshot().Listen }

// ListenQUIC binds the relay's UDP/QUIC listener on the same public address
// as its TCP/TLS listener. The caller starts the returned server with Serve
// and closes it during shutdown. The relay certificate is cloned internally.
func (a *App) ListenQUIC() (*lc.QUICServer, error) {
	if a == nil || a.relay == nil || a.tlsConfig == nil {
		return nil, errors.New("panel: relay QUIC listener is unavailable")
	}
	return a.relay.ListenQUIC(a.RelayListen(), a.relayQUICTLSConfig())
}

func (a *App) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", a.handleHealth)
	mux.HandleFunc("GET /api/auth/status", a.handleAuthStatus)
	mux.HandleFunc("POST /api/setup", a.handleSetup)
	mux.HandleFunc("POST /api/auth/login", a.handleLogin)
	mux.HandleFunc("POST /api/auth/logout", a.handleLogout)
	mux.HandleFunc("GET /api/overview", a.view(a.handleOverview))
	mux.HandleFunc("GET /api/audit", a.auth(a.handleAuditHistory))
	mux.HandleFunc("GET /api/auth-audit", a.auth(a.handleAuthAuditHistory))
	mux.HandleFunc("PUT /api/transport", a.audited("transport.update", a.handleUpdateTransport))
	mux.HandleFunc("GET /api/notifications", a.auth(a.handleGetNotifications))
	mux.HandleFunc("PUT /api/notifications", a.audited("notifications.update", a.handleUpdateNotifications))
	mux.HandleFunc("POST /api/notifications/test", a.audited("notifications.test", a.handleTestNotification))
	mux.HandleFunc("GET /api/clients", a.view(a.handleListClients))
	mux.HandleFunc("POST /api/clients", a.audited("client.create", a.handleCreateClient))
	mux.HandleFunc("PATCH /api/clients/{id}", a.audited("client.update", a.handleUpdateClient))
	mux.HandleFunc("DELETE /api/clients/{id}", a.audited("client.delete", a.handleDeleteClient))
	mux.HandleFunc("POST /api/clients/{id}/rotate", a.audited("client.rotate", a.handleRotateClient))
	mux.HandleFunc("POST /api/clients/{id}/reset-traffic", a.audited("client.reset_traffic", a.handleResetClientTraffic))
	mux.HandleFunc("GET /api/clients/{id}/bundle", a.auth(a.handleBundle))
	mux.HandleFunc("GET /api/operators", a.auth(a.handleListOperators))
	mux.HandleFunc("POST /api/operators", a.audited("operator.create", a.handleCreateOperator))
	mux.HandleFunc("PATCH /api/operators/{id}", a.audited("operator.update", a.handleUpdateOperator))
	mux.HandleFunc("DELETE /api/operators/{id}", a.audited("operator.delete", a.handleDeleteOperator))
	mux.HandleFunc("POST /api/operators/{id}/totp", a.audited("operator.totp_begin", a.handleBeginOperatorTOTP))
	mux.HandleFunc("POST /api/operators/{id}/totp/confirm", a.audited("operator.totp_confirm", a.handleConfirmOperatorTOTP))
	mux.HandleFunc("POST /api/operators/{id}/totp/recovery-codes", a.audited("operator.totp_recovery_regenerate", a.handleRegenerateOperatorTOTPRecoveryCodes))
	mux.HandleFunc("DELETE /api/operators/{id}/totp", a.audited("operator.totp_disable", a.handleDisableOperatorTOTP))
	mux.Handle("/api/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "endpoint not found")
	}))
	mux.Handle("/", webui.Handler())
	return a.securityHeaders(a.requireJSONHeader(mux))
}

func (a *App) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; font-src 'self'; object-src 'none'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		if r.TLS != nil {
			// Only HTTPS responses may pin the browser to TLS. A plaintext
			// loopback response must never be allowed to set transport policy.
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		if len(r.URL.Path) >= 5 && r.URL.Path[:5] == "/api/" {
			h.Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

// requireJSONHeader provides a simple same-origin CSRF boundary in addition to
// the SameSite=Strict session cookie. Browsers cannot add a custom header to a
// cross-site form or a simple cross-origin request without CORS approval.
func (a *App) requireJSONHeader(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}
		if r.Header.Get(csrfHeaderName) != csrfHeaderValue {
			writeError(w, http.StatusForbidden, "missing same-origin request marker")
			return
		}
		next.ServeHTTP(w, r)
	})
}
