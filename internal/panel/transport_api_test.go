package panel

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LegspCpd/lc/internal/lc"
)

func TestTransportSelectionPersistsAndExportsBundles(t *testing.T) {
	dir := t.TempDir()
	api := newTestAPI(t, dir)
	if status, _, body := api.request(http.MethodPost, "/api/setup", passwordRequest{Password: "correct horse battery staple"}); status != http.StatusCreated {
		t.Fatalf("setup: %d %s", status, body)
	}
	status, _, body := api.request(http.MethodGet, "/api/overview", nil)
	if status != http.StatusOK {
		t.Fatalf("overview: %d %s", status, body)
	}
	initial := decodeBody[overviewResponse](t, body)
	if initial.Transport.Mode != lc.TransportHTTPS || initial.Transport.Fingerprint != lc.FingerprintGo || initial.Transport.Path != initial.StreamPath {
		t.Fatalf("unexpected initial transport: %+v", initial.Transport)
	}

	status, _, body = api.request(http.MethodPost, "/api/clients", map[string]any{"name": "Mobile"})
	if status != http.StatusCreated {
		t.Fatalf("create client: %d %s", status, body)
	}
	created := decodeBody[createdResponse](t, body)

	selection := lc.TransportConfig{Mode: lc.TransportWS, Path: "/v2/media-stream", Fingerprint: lc.FingerprintChrome, InnerHybridPQ: true, PaddingBlocks: 17, IdleCoverMS: 30000}
	status, _, body = api.request(http.MethodPut, "/api/transport", map[string]any{"transport": selection})
	if status != http.StatusOK {
		t.Fatalf("update transport: %d %s", status, body)
	}
	updated := decodeBody[struct {
		Transport      lc.TransportConfig  `json:"transport"`
		TransportUsage []lc.TransportUsage `json:"transport_usage"`
	}](t, body)
	if updated.Transport != selection {
		t.Fatalf("updated transport = %+v, want %+v", updated.Transport, selection)
	}
	if len(updated.TransportUsage) != 5 {
		t.Fatalf("transport usage rows = %d", len(updated.TransportUsage))
	}
	status, _, body = api.request(http.MethodGet, "/api/overview", nil)
	if status != http.StatusOK {
		t.Fatalf("overview after selection: %d %s", status, body)
	}
	overview := decodeBody[overviewResponse](t, body)
	if overview.Transport != selection || overview.StreamPath != selection.Path {
		t.Fatalf("overview did not apply transport: %+v", overview)
	}

	status, _, bundle := api.request(http.MethodGet, "/api/clients/"+created.Client.ID+"/bundle", nil)
	if status != http.StatusOK {
		t.Fatalf("bundle: %d", status)
	}
	zr, err := zip.NewReader(bytes.NewReader(bundle), int64(len(bundle)))
	if err != nil {
		t.Fatal(err)
	}
	var bundled lc.ClientConfig
	for _, f := range zr.File {
		if f.Name != "client.json" {
			continue
		}
		rc, openErr := f.Open()
		if openErr != nil {
			t.Fatal(openErr)
		}
		raw, readErr := io.ReadAll(rc)
		_ = rc.Close()
		if readErr != nil {
			t.Fatal(readErr)
		}
		if err = json.Unmarshal(raw, &bundled); err != nil {
			t.Fatalf("decode bundled client.json: %v", err)
		}
	}
	if bundled.Transport != selection {
		t.Fatalf("bundle transport = %+v, want %+v", bundled.Transport, selection)
	}
	if bundled.ServerURL != "https://relay.example.test"+selection.Path {
		t.Fatalf("bundle URL did not follow transport path: %q", bundled.ServerURL)
	}

	for _, invalid := range []map[string]any{
		{"transport": map[string]any{"mode": "quic", "path": "/x", "fingerprint": "chrome"}},
		{"transport": map[string]any{"mode": "ws", "path": "/bad?query", "fingerprint": "chrome"}},
		{"transport": map[string]any{"mode": "ws", "path": "/x", "fingerprint": "unknown"}},
		{"transport": map[string]any{"mode": "https", "path": "/x", "fingerprint": "chrome", "padding_blocks": -1}},
		{"transport": map[string]any{"mode": "https", "path": "/x", "fingerprint": "chrome", "padding_blocks": lc.MaxPaddingBlocks + 1}},
		{"transport": map[string]any{"mode": "https", "path": "/x", "fingerprint": "chrome", "idle_cover_ms": lc.MinIdleCoverMS - 1}},
		{"transport": map[string]any{"mode": "https", "path": "/x", "fingerprint": "chrome", "idle_cover_ms": lc.MaxIdleCoverMS + 1}},
		{"transport": map[string]any{"mode": "quic", "path": "/x", "fingerprint": "golang", "lc_quic_packet_obfuscation": "salamander", "lc_quic_packet_password": "too-short"}},
		{"transport": map[string]any{"mode": "grpc", "path": "/x", "fingerprint": "golang", "lc_quic_packet_obfuscation": "salamander", "lc_quic_packet_password": "seventeen-bytes!!"}},
		{"transport": map[string]any{"mode": "quic", "path": "/x", "fingerprint": "golang", "lc_quic_packet_obfuscation": "none", "lc_quic_packet_password": "seventeen-bytes!!"}},
		{"transport": map[string]any{"mode": "quic", "path": "/x", "fingerprint": "golang", "lc_quic_packet_obfuscation": "salamander-native", "lc_quic_packet_password": "k3y"}},
		{"transport": map[string]any{"mode": "quic", "path": "/x", "fingerprint": "golang", "lc_quic_packet_obfuscation": "salamander-native"}},
		{"transport": map[string]any{"mode": "quic", "path": "/x", "fingerprint": "golang", "lc_quic_packet_obfuscation": "salamander-native", "lc_quic_packet_password": strings.Repeat("z", lc.MaxQUICNativeSalamanderPSKBytes+1)}},
		{"transport": map[string]any{"mode": "https", "path": "/x", "fingerprint": "golang", "lc_quic_packet_obfuscation": "salamander-native", "lc_quic_packet_password": "abcd"}},
	} {
		if status, _, _ = api.request(http.MethodPut, "/api/transport", invalid); status != http.StatusBadRequest {
			t.Fatalf("invalid selection status = %d", status)
		}
	}
	status, _, body = api.request(http.MethodGet, "/api/overview", nil)
	if status != http.StatusOK || decodeBody[overviewResponse](t, body).Transport != selection {
		t.Fatalf("invalid updates changed live transport: %d %s", status, body)
	}

	// A fresh App loads panel.json, then synchronizes server.json for standalone use.
	restarted := newTestAPI(t, dir)
	if status, _, body = restarted.request(http.MethodPost, "/api/auth/login", passwordRequest{Password: "correct horse battery staple"}); status != http.StatusOK {
		t.Fatalf("login after restart: %d %s", status, body)
	}
	status, _, body = restarted.request(http.MethodGet, "/api/overview", nil)
	if status != http.StatusOK || decodeBody[overviewResponse](t, body).Transport != selection {
		t.Fatalf("transport not persisted across restart: %d %s", status, body)
	}
	sc, err := lc.LoadServerConfig(filepath.Join(dir, "server.json"))
	if err != nil {
		t.Fatal(err)
	}
	if sc.Transport != selection {
		t.Fatalf("standalone relay config was not synchronized: %+v", sc.Transport)
	}

	quicSelection := lc.TransportConfig{Mode: lc.TransportQUIC, Path: "/v2/quic-session", Fingerprint: lc.FingerprintGo, PaddingBlocks: 13, IdleCoverMS: 30000,
		QUICPacketObfuscation: lc.QUICPacketObfuscationSalamander, QUICPacketPassword: "panel-persistence-test-secret", QUICDatagrams: true}
	status, _, body = restarted.request(http.MethodPut, "/api/transport", map[string]any{"transport": quicSelection})
	if status != http.StatusOK {
		t.Fatalf("select QUIC: %d %s", status, body)
	}
	quicUpdated := decodeBody[struct {
		Transport      lc.TransportConfig  `json:"transport"`
		TransportUsage []lc.TransportUsage `json:"transport_usage"`
	}](t, body)
	if quicUpdated.Transport != quicSelection || len(quicUpdated.TransportUsage) != 5 || quicUpdated.TransportUsage[4].Mode != lc.TransportQUIC {
		t.Fatalf("QUIC update = %+v", quicUpdated)
	}
	status, _, bundle = restarted.request(http.MethodGet, "/api/clients/"+created.Client.ID+"/bundle", nil)
	if status != http.StatusOK {
		t.Fatalf("QUIC bundle: %d", status)
	}
	zr, err = zip.NewReader(bytes.NewReader(bundle), int64(len(bundle)))
	if err != nil {
		t.Fatal(err)
	}
	var quicBundled *lc.ClientConfig
	for _, f := range zr.File {
		if f.Name != "client.json" {
			continue
		}
		rc, openErr := f.Open()
		if openErr != nil {
			t.Fatal(openErr)
		}
		raw, readErr := io.ReadAll(rc)
		_ = rc.Close()
		if readErr != nil {
			t.Fatal(readErr)
		}
		var decoded lc.ClientConfig
		if err = json.Unmarshal(raw, &decoded); err != nil {
			t.Fatalf("decode bundled QUIC client.json: %v", err)
		}
		quicBundled = &decoded
	}
	if quicBundled == nil || quicBundled.Transport != quicSelection || quicBundled.ServerURL != "https://relay.example.test"+quicSelection.Path {
		t.Fatalf("QUIC bundle = %+v", quicBundled)
	}
	again := newTestAPI(t, dir)
	if status, _, body = again.request(http.MethodPost, "/api/auth/login", passwordRequest{Password: "correct horse battery staple"}); status != http.StatusOK {
		t.Fatalf("login after QUIC restart: %d %s", status, body)
	}
	status, _, body = again.request(http.MethodGet, "/api/overview", nil)
	if status != http.StatusOK || decodeBody[overviewResponse](t, body).Transport != quicSelection {
		t.Fatalf("QUIC transport not persisted: %d %s", status, body)
	}

	nativeSelection := quicSelection
	nativeSelection.Path = "/v2/native-quic-session"
	nativeSelection.QUICPacketObfuscation = lc.QUICPacketObfuscationNativeSalamander
	nativeSelection.QUICPacketPassword = "k3y!" // Four UTF-8 bytes; legacy AEAD minimum does not apply.
	status, _, body = again.request(http.MethodPut, "/api/transport", map[string]any{"transport": nativeSelection})
	if status != http.StatusOK {
		t.Fatalf("select native Salamander: %d %s", status, body)
	}
	if got := decodeBody[struct {
		Transport lc.TransportConfig `json:"transport"`
	}](t, body); got.Transport != nativeSelection {
		t.Fatalf("native Salamander update = %+v, want %+v", got.Transport, nativeSelection)
	}
	status, _, bundle = again.request(http.MethodGet, "/api/clients/"+created.Client.ID+"/bundle", nil)
	if status != http.StatusOK {
		t.Fatalf("native Salamander bundle: %d", status)
	}
	zr, err = zip.NewReader(bytes.NewReader(bundle), int64(len(bundle)))
	if err != nil {
		t.Fatal(err)
	}
	bundledNative := false
	for _, f := range zr.File {
		if f.Name != "client.json" {
			continue
		}
		rc, openErr := f.Open()
		if openErr != nil {
			t.Fatal(openErr)
		}
		var decoded lc.ClientConfig
		decodeErr := json.NewDecoder(rc).Decode(&decoded)
		_ = rc.Close()
		if decodeErr != nil {
			t.Fatalf("decode bundled native Salamander client.json: %v", decodeErr)
		}
		bundledNative = decoded.Transport == nativeSelection && decoded.ServerURL == "https://relay.example.test"+nativeSelection.Path
	}
	if !bundledNative {
		t.Fatal("native Salamander profile and short PSK were not exported unchanged in client bundle")
	}
	afterNative := newTestAPI(t, dir)
	if status, _, body = afterNative.request(http.MethodPost, "/api/auth/login", passwordRequest{Password: "correct horse battery staple"}); status != http.StatusOK {
		t.Fatalf("login after native Salamander restart: %d %s", status, body)
	}
	status, _, body = afterNative.request(http.MethodGet, "/api/overview", nil)
	if status != http.StatusOK || decodeBody[overviewResponse](t, body).Transport != nativeSelection {
		t.Fatalf("native Salamander transport not persisted: %d %s", status, body)
	}

	jitterOnly := nativeSelection
	jitterOnly.QUICDatagramJitterMS = 37
	status, _, body = afterNative.request(http.MethodPut, "/api/transport", map[string]any{"transport": jitterOnly})
	if status != http.StatusOK {
		t.Fatalf("select native datagram jitter without fragmentation: %d %s", status, body)
	}
	if got := decodeBody[struct {
		Transport lc.TransportConfig `json:"transport"`
	}](t, body); got.Transport != jitterOnly {
		t.Fatalf("standalone native datagram jitter update = %+v, want %+v", got.Transport, jitterOnly)
	}
	afterJitter := newTestAPI(t, dir)
	if status, _, body = afterJitter.request(http.MethodPost, "/api/auth/login", passwordRequest{Password: "correct horse battery staple"}); status != http.StatusOK {
		t.Fatalf("login after jitter restart: %d %s", status, body)
	}
	status, _, body = afterJitter.request(http.MethodGet, "/api/overview", nil)
	if status != http.StatusOK || decodeBody[overviewResponse](t, body).Transport != jitterOnly {
		t.Fatalf("standalone native datagram jitter not persisted: %d %s", status, body)
	}

	paddedSelection := nativeSelection
	paddedSelection.QUICDatagramFragmentSize = 512
	paddedSelection.QUICDatagramFragmentRedundancy = 1
	paddedSelection.QUICDatagramPadding = true
	paddedSelection.QUICDatagramJitterMS = 37
	status, _, body = afterNative.request(http.MethodPut, "/api/transport", map[string]any{"transport": paddedSelection})
	if status != http.StatusOK {
		t.Fatalf("select fixed-length padding: %d %s", status, body)
	}
	if got := decodeBody[struct {
		Transport lc.TransportConfig `json:"transport"`
	}](t, body); got.Transport != paddedSelection {
		t.Fatalf("padded native datagram update = %+v, want %+v", got.Transport, paddedSelection)
	}
	for _, invalid := range []map[string]any{
		{"transport": map[string]any{"mode": "quic", "path": "/x", "fingerprint": "golang", "lc_quic_datagrams": true, "lc_quic_datagram_padding": true}},
		{"transport": map[string]any{"mode": "quic", "path": "/x", "fingerprint": "golang", "lc_quic_datagrams": true, "lc_quic_datagram_fragment_size": lc.MinQUICDatagramPaddingSize - 1, "lc_quic_datagram_padding": true}},
		{"transport": map[string]any{"mode": "quic", "path": "/x", "fingerprint": "golang", "lc_quic_datagram_fragment_size": 512, "lc_quic_datagram_padding": true}},
		{"transport": map[string]any{"mode": "https", "path": "/x", "fingerprint": "golang", "lc_quic_datagrams": true, "lc_quic_datagram_fragment_size": 512, "lc_quic_datagram_padding": true}},
		{"transport": map[string]any{"mode": "quic", "path": "/x", "fingerprint": "golang", "lc_quic_datagrams": true, "lc_quic_datagram_jitter_ms": -1}},
		{"transport": map[string]any{"mode": "quic", "path": "/x", "fingerprint": "golang", "lc_quic_datagrams": true, "lc_quic_datagram_jitter_ms": lc.MaxQUICDatagramJitterMS + 1}},
		{"transport": map[string]any{"mode": "quic", "path": "/x", "fingerprint": "golang", "lc_quic_datagram_jitter_ms": 10}},
		{"transport": map[string]any{"mode": "https", "path": "/x", "fingerprint": "golang", "lc_quic_datagram_jitter_ms": 10}},
	} {
		if status, _, _ = afterNative.request(http.MethodPut, "/api/transport", invalid); status != http.StatusBadRequest {
			t.Fatalf("invalid padding selection status = %d", status)
		}
	}
	status, _, body = afterNative.request(http.MethodGet, "/api/overview", nil)
	if status != http.StatusOK || decodeBody[overviewResponse](t, body).Transport != paddedSelection {
		t.Fatalf("invalid padding updates changed live transport: %d %s", status, body)
	}
	status, _, bundle = afterNative.request(http.MethodGet, "/api/clients/"+created.Client.ID+"/bundle", nil)
	if status != http.StatusOK {
		t.Fatalf("padded native datagram bundle: %d", status)
	}
	zr, err = zip.NewReader(bytes.NewReader(bundle), int64(len(bundle)))
	if err != nil {
		t.Fatal(err)
	}
	bundledPadding := false
	for _, f := range zr.File {
		if f.Name != "client.json" {
			continue
		}
		rc, openErr := f.Open()
		if openErr != nil {
			t.Fatal(openErr)
		}
		var decoded lc.ClientConfig
		decodeErr := json.NewDecoder(rc).Decode(&decoded)
		_ = rc.Close()
		if decodeErr != nil {
			t.Fatalf("decode bundled padded client.json: %v", decodeErr)
		}
		bundledPadding = decoded.Transport == paddedSelection && decoded.ServerURL == "https://relay.example.test"+paddedSelection.Path
	}
	if !bundledPadding {
		t.Fatal("fixed-length padding, fragment target and redundancy were not exported unchanged in client bundle")
	}
	afterPadded := newTestAPI(t, dir)
	if status, _, body = afterPadded.request(http.MethodPost, "/api/auth/login", passwordRequest{Password: "correct horse battery staple"}); status != http.StatusOK {
		t.Fatalf("login after padded restart: %d %s", status, body)
	}
	status, _, body = afterPadded.request(http.MethodGet, "/api/overview", nil)
	if status != http.StatusOK || decodeBody[overviewResponse](t, body).Transport != paddedSelection {
		t.Fatalf("padded native datagram transport not persisted: %d %s", status, body)
	}
	sc, err = lc.LoadServerConfig(filepath.Join(dir, "server.json"))
	if err != nil {
		t.Fatal(err)
	}
	if sc.Transport != paddedSelection {
		t.Fatalf("standalone relay config did not persist padding: %+v", sc.Transport)
	}

	fecSelection := paddedSelection
	fecSelection.QUICDatagramFEC = true
	status, _, body = afterPadded.request(http.MethodPut, "/api/transport", map[string]any{"transport": fecSelection})
	if status != http.StatusOK {
		t.Fatalf("select single-erasure parity: %d %s", status, body)
	}
	if got := decodeBody[struct {
		Transport lc.TransportConfig `json:"transport"`
	}](t, body); got.Transport != fecSelection {
		t.Fatalf("parity native datagram update = %+v, want %+v", got.Transport, fecSelection)
	}
	for _, invalid := range []map[string]any{
		{"transport": map[string]any{"mode": "quic", "path": "/x", "fingerprint": "golang", "lc_quic_datagrams": true, "lc_quic_datagram_fec": true}},
		{"transport": map[string]any{"mode": "quic", "path": "/x", "fingerprint": "golang", "lc_quic_datagram_fragment_size": 512, "lc_quic_datagram_fec": true}},
		{"transport": map[string]any{"mode": "https", "path": "/x", "fingerprint": "golang", "lc_quic_datagrams": true, "lc_quic_datagram_fragment_size": 512, "lc_quic_datagram_fec": true}},
		{"transport": map[string]any{"mode": "quic", "path": "/x", "fingerprint": "golang", "lc_quic_datagrams": true, "lc_quic_datagram_fec": "yes"}},
	} {
		if status, _, _ = afterPadded.request(http.MethodPut, "/api/transport", invalid); status != http.StatusBadRequest {
			t.Fatalf("invalid parity selection status = %d", status)
		}
	}
	status, _, body = afterPadded.request(http.MethodGet, "/api/overview", nil)
	if status != http.StatusOK || decodeBody[overviewResponse](t, body).Transport != fecSelection {
		t.Fatalf("invalid parity updates changed live transport: %d %s", status, body)
	}
	status, _, bundle = afterPadded.request(http.MethodGet, "/api/clients/"+created.Client.ID+"/bundle", nil)
	if status != http.StatusOK {
		t.Fatalf("parity native datagram bundle: %d", status)
	}
	zr, err = zip.NewReader(bytes.NewReader(bundle), int64(len(bundle)))
	if err != nil {
		t.Fatal(err)
	}
	bundledFEC := false
	for _, f := range zr.File {
		if f.Name != "client.json" {
			continue
		}
		rc, openErr := f.Open()
		if openErr != nil {
			t.Fatal(openErr)
		}
		var decoded lc.ClientConfig
		decodeErr := json.NewDecoder(rc).Decode(&decoded)
		_ = rc.Close()
		if decodeErr != nil {
			t.Fatalf("decode bundled parity client.json: %v", decodeErr)
		}
		bundledFEC = decoded.Transport == fecSelection && decoded.ServerURL == "https://relay.example.test"+fecSelection.Path
	}
	if !bundledFEC {
		t.Fatal("single-erasure parity setting was not exported unchanged in client bundle")
	}
	afterFEC := newTestAPI(t, dir)
	if status, _, body = afterFEC.request(http.MethodPost, "/api/auth/login", passwordRequest{Password: "correct horse battery staple"}); status != http.StatusOK {
		t.Fatalf("login after parity restart: %d %s", status, body)
	}
	status, _, body = afterFEC.request(http.MethodGet, "/api/overview", nil)
	if status != http.StatusOK || decodeBody[overviewResponse](t, body).Transport != fecSelection {
		t.Fatalf("parity native datagram transport not persisted: %d %s", status, body)
	}
	sc, err = lc.LoadServerConfig(filepath.Join(dir, "server.json"))
	if err != nil {
		t.Fatal(err)
	}
	if sc.Transport != fecSelection {
		t.Fatalf("standalone relay config did not persist parity: %+v", sc.Transport)
	}

	// Parity does not require the 134-byte padding floor: the 128-byte
	// fragment limit is valid with FEC alone, without padding or redundancy.
	parityMinimum := lc.TransportConfig{Mode: lc.TransportQUIC, Path: "/v2/parity-min-session", Fingerprint: lc.FingerprintGo,
		QUICDatagrams: true, QUICDatagramFragmentSize: lc.MinQUICDatagramFragmentSize, QUICDatagramFEC: true}
	status, _, body = afterFEC.request(http.MethodPut, "/api/transport", map[string]any{"transport": parityMinimum})
	if status != http.StatusOK {
		t.Fatalf("select minimum parity: %d %s", status, body)
	}
	if got := decodeBody[struct {
		Transport lc.TransportConfig `json:"transport"`
	}](t, body); got.Transport != parityMinimum {
		t.Fatalf("minimum parity update = %+v, want %+v", got.Transport, parityMinimum)
	}
}
