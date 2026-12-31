package panel

import (
	"crypto/tls"
	"reflect"
	"testing"

	"github.com/LegspCpd/lc/internal/lc"
)

func TestRelayHybridPQPolicySwitchesNewHandshakes(t *testing.T) {
	api := newTestAPI(t, t.TempDir())
	app := api.app
	if app.tlsConfig == nil || app.tlsConfig.GetConfigForClient == nil {
		t.Fatal("relay TLS configuration has no dynamic policy callback")
	}
	tcp := app.TLSConfig()
	disabled, err := tcp.GetConfigForClient(&tls.ClientHelloInfo{})
	if err != nil || disabled != nil {
		t.Fatalf("default policy must leave base TLS configuration unchanged: cfg=%v err=%v", disabled, err)
	}

	enabled := app.store.snapshot().Transport
	enabled.TLSHybridPQ = true
	if _, err = app.store.setTransport(enabled); err != nil {
		t.Fatal(err)
	}
	if _, err = app.relay.ReloadTransport(enabled); err != nil {
		t.Fatal(err)
	}
	assertPolicy := func(t *testing.T, cfg *tls.Config, wantALPN []string) {
		t.Helper()
		if cfg == nil {
			t.Fatal("enabled policy returned no restricted configuration")
		}
		if cfg.MinVersion != tls.VersionTLS13 || len(cfg.CurvePreferences) != 1 || cfg.CurvePreferences[0] != tls.X25519MLKEM768 || !cfg.SessionTicketsDisabled {
			t.Fatalf("restricted TLS policy not applied: min=%x curves=%v ticketsDisabled=%v", cfg.MinVersion, cfg.CurvePreferences, cfg.SessionTicketsDisabled)
		}
		if !reflect.DeepEqual(cfg.NextProtos, wantALPN) {
			t.Fatalf("ALPN changed: got %v, want %v", cfg.NextProtos, wantALPN)
		}
		if len(cfg.Certificates) == 0 {
			t.Fatal("certificate missing from restricted configuration")
		}
	}

	gotTCP, err := tcp.GetConfigForClient(&tls.ClientHelloInfo{})
	if err != nil {
		t.Fatal(err)
	}
	assertPolicy(t, gotTCP, []string{"h2", "http/1.1"})
	if gotTCP == app.tlsConfig || gotTCP.GetConfigForClient != nil {
		t.Fatal("TLS callback must return a detached restricted configuration")
	}

	quicBase := app.relayQUICTLSConfig()
	gotQUIC, err := quicBase.GetConfigForClient(&tls.ClientHelloInfo{})
	if err != nil {
		t.Fatal(err)
	}
	assertPolicy(t, gotQUIC, []string{lc.QUICALPN})

	enabled.TLSHybridPQ = false
	if _, err = app.store.setTransport(enabled); err != nil {
		t.Fatal(err)
	}
	if _, err = app.relay.ReloadTransport(enabled); err != nil {
		t.Fatal(err)
	}
	if disabled, err = tcp.GetConfigForClient(&tls.ClientHelloInfo{}); err != nil || disabled != nil {
		t.Fatalf("disabling policy must restore default TLS settings: cfg=%v err=%v", disabled, err)
	}
	if disabled, err = quicBase.GetConfigForClient(&tls.ClientHelloInfo{}); err != nil || disabled != nil {
		t.Fatalf("disabling policy must restore default QUIC TLS settings: cfg=%v err=%v", disabled, err)
	}
}
