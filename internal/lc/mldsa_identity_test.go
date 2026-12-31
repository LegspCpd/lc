package lc

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/cloudflare/circl/sign/mldsa/mldsa65"
)

func TestMLDSA65KeyFileLifecycleAndEncoding(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "server.mldsa.key")
	publicText, err := WriteMLDSA65KeyFile(path)
	if err != nil {
		t.Fatalf("WriteMLDSA65KeyFile: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("new ML-DSA-65 seed file mode = %o, want 600", info.Mode().Perm())
	}
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(original)))
	if err != nil || len(seed) != mldsa65.SeedSize {
		t.Fatalf("seed file is not a base64 ML-DSA-65 seed: len=%d err=%v", len(seed), err)
	}
	publicKey, err := decodeMLDSA65PublicKey(publicText)
	if err != nil {
		t.Fatalf("decode generated public key: %v", err)
	}
	if len(publicKey.Bytes()) != mldsa65.PublicKeySize {
		t.Fatalf("generated ML-DSA-65 public key length = %d", len(publicKey.Bytes()))
	}
	privateKey, err := decodeMLDSA65KeyFile(path)
	if err != nil {
		t.Fatalf("decode generated private seed: %v", err)
	}
	derived, ok := privateKey.Public().(*mldsa65.PublicKey)
	if !ok || !bytes.Equal(derived.Bytes(), publicKey.Bytes()) {
		t.Fatal("seed-derived ML-DSA-65 public key does not match the printed public key")
	}
	// Whitespace around the base64 value is accepted; the canonical encoding
	// printed by the generator is one line.
	if _, err = decodeMLDSA65PublicKey(" \n" + publicText + "\n"); err != nil {
		t.Fatalf("decode whitespace-wrapped generated public key: %v", err)
	}
	if _, err = WriteMLDSA65KeyFile(path); err == nil {
		t.Fatal("key generation overwrote an existing private seed")
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(after, original) {
		t.Fatal("failed key generation modified an existing private seed")
	}
	second, err := WriteMLDSA65KeyFile(filepath.Join(dir, "other.mldsa.key"))
	if err != nil {
		t.Fatalf("second WriteMLDSA65KeyFile: %v", err)
	}
	if second == publicText {
		t.Fatal("two generated ML-DSA-65 identities are identical")
	}
}

func TestMLDSA65IdentityRejectsMalformedMaterial(t *testing.T) {
	dir := t.TempDir()
	validPath := filepath.Join(dir, "valid.mldsa.key")
	publicText, err := WriteMLDSA65KeyFile(validPath)
	if err != nil {
		t.Fatal(err)
	}
	publicRaw, err := base64.StdEncoding.DecodeString(publicText)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		text string
	}{
		{name: "not base64", text: "%%%not-a-key%%%"},
		{name: "short public key", text: base64.StdEncoding.EncodeToString(publicRaw[:len(publicRaw)-1])},
		{name: "long public key", text: base64.StdEncoding.EncodeToString(append(append([]byte(nil), publicRaw...), 0))},
		{name: "empty public key", text: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := decodeMLDSA65PublicKey(tc.text); err == nil {
				t.Fatal("malformed ML-DSA-65 public key was accepted")
			}
		})
	}
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{name: "not base64", data: []byte("not base64!\n")},
		{name: "short seed", data: []byte(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, mldsa65.SeedSize-1)))},
		{name: "long seed", data: []byte(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, mldsa65.SeedSize+1)))},
	} {
		t.Run("private/"+tc.name, func(t *testing.T) {
			path := filepath.Join(dir, strings.ReplaceAll(tc.name, " ", "-")+".key")
			if err = os.WriteFile(path, tc.data, 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := decodeMLDSA65KeyFile(path); err == nil {
				t.Fatal("malformed ML-DSA-65 seed was accepted")
			}
		})
	}
}

func TestInnerMLDSAConfigResolutionAndConstructors(t *testing.T) {
	dir := t.TempDir()
	if _, err := InitState(dir, "example.com", "", "127.0.0.1:0", "127.0.0.1:0"); err != nil {
		t.Fatalf("InitState: %v", err)
	}
	serverConfigPath := filepath.Join(dir, "server.json")
	clientConfigPath := filepath.Join(dir, "client.json")
	sc, err := LoadServerConfig(serverConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	cc, err := LoadClientConfig(clientConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	serverSeedName := "server.mldsa.key"
	clientSeedName := "client.mldsa.key"
	serverPublic, err := WriteMLDSA65KeyFile(filepath.Join(dir, serverSeedName))
	if err != nil {
		t.Fatal(err)
	}
	clientPublic, err := WriteMLDSA65KeyFile(filepath.Join(dir, clientSeedName))
	if err != nil {
		t.Fatal(err)
	}
	sc.Transport.InnerHybridPQ = true
	sc.MLDSAIdentityFile = serverSeedName
	sc.MLDSAClients = map[string]string{cc.ClientID: clientPublic}
	cc.Transport.InnerHybridPQ = true
	cc.MLDSAPrivateKeyFile = clientSeedName
	cc.ServerMLDSAPublicKey = serverPublic
	rawServer, err := json.MarshalIndent(sc, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	rawClient, err := json.MarshalIndent(cc, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(serverConfigPath, rawServer, 0o600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(clientConfigPath, rawClient, 0o600); err != nil {
		t.Fatal(err)
	}
	sc, err = LoadServerConfig(serverConfigPath)
	if err != nil {
		t.Fatalf("reload ML-DSA server config: %v", err)
	}
	cc, err = LoadClientConfig(clientConfigPath)
	if err != nil {
		t.Fatalf("reload ML-DSA client config: %v", err)
	}
	if sc.MLDSAIdentityFile != filepath.Join(dir, serverSeedName) || cc.MLDSAPrivateKeyFile != filepath.Join(dir, clientSeedName) {
		t.Fatalf("relative ML-DSA seed paths were not resolved: server=%q client=%q", sc.MLDSAIdentityFile, cc.MLDSAPrivateKeyFile)
	}
	if len(sc.MLDSAClients) != 1 || sc.MLDSAClients[cc.ClientID] != clientPublic || cc.ServerMLDSAPublicKey != serverPublic {
		t.Fatal("ML-DSA pins changed across strict JSON config round-trip")
	}
	relay, err := NewServer(sc)
	if err != nil {
		t.Fatalf("NewServer with ML-DSA material: %v", err)
	}
	if relay.innerMLDSA == nil || len(relay.innerMLDSA.allowed) != 1 {
		t.Fatal("NewServer did not activate its complete ML-DSA-65 key bundle")
	}
	client, err := NewClient(cc)
	if err != nil {
		t.Fatalf("NewClient with ML-DSA material: %v", err)
	}
	defer client.Close()
	if client.innerMLDSA == nil || client.innerMLDSA.private == nil || client.innerMLDSA.serverPublic == nil {
		t.Fatal("NewClient did not activate its complete ML-DSA-65 key bundle")
	}
	serverDerived := relay.innerMLDSA.private.Public().(*mldsa65.PublicKey)
	if !bytes.Equal(serverDerived.Bytes(), client.innerMLDSA.serverPublic.Bytes()) {
		t.Fatal("client server ML-DSA pin does not match the server identity file")
	}
	clientDerived := client.innerMLDSA.private.Public().(*mldsa65.PublicKey)
	allowedClientKey := relay.innerMLDSA.allowed[string(client.clientPriv.Public().(ed25519.PublicKey))]
	if allowedClientKey == nil || !bytes.Equal(clientDerived.Bytes(), allowedClientKey.Bytes()) {
		t.Fatal("server client ML-DSA pin is not associated with the configured Ed25519 client identity")
	}
	if err = relay.ReloadClients(sc.Clients); err != nil {
		t.Fatalf("ML-DSA server rejected unchanged pinned clients: %v", err)
	}
	added, err := NewClientCredentials()
	if err != nil {
		t.Fatal(err)
	}
	expanded := map[string]string{added.ID: added.PublicKey}
	for id, key := range sc.Clients {
		expanded[id] = key
	}
	if err = relay.ReloadClients(expanded); err == nil || !strings.Contains(err.Error(), "no pinned ML-DSA-65 identity") {
		t.Fatalf("ML-DSA server accepted a client without a pinned identity: %v", err)
	}
	relay.mu.RLock()
	activeClients := len(relay.allowed)
	relay.mu.RUnlock()
	if activeClients != 1 {
		t.Fatalf("failed ML-DSA reload changed the active classic clients: %d", activeClients)
	}
	if err = relay.ReloadClients(map[string]string{}); err != nil {
		t.Fatalf("ML-DSA server could not remove authorized clients: %v", err)
	}
}

func TestInnerMLDSAPartialConfigurationFailsClosed(t *testing.T) {
	dir := t.TempDir()
	seedPath := filepath.Join(dir, "one.mldsa.key")
	publicText, err := WriteMLDSA65KeyFile(seedPath)
	if err != nil {
		t.Fatal(err)
	}
	enabled := TransportConfig{InnerHybridPQ: true}
	disabled := TransportConfig{}
	for _, tc := range []struct {
		name    string
		cfg     ClientConfig
		tc      TransportConfig
		wantErr string
	}{
		{name: "default off", tc: disabled},
		{name: "private seed without server pin", cfg: ClientConfig{MLDSAPrivateKeyFile: seedPath}, tc: enabled, wantErr: "configured together"},
		{name: "server pin without private seed", cfg: ClientConfig{ServerMLDSAPublicKey: publicText}, tc: enabled, wantErr: "configured together"},
		{name: "keys without explicit hybrid flag", cfg: ClientConfig{MLDSAPrivateKeyFile: seedPath, ServerMLDSAPublicKey: publicText}, tc: disabled, wantErr: "requires lc_inner_hybrid_pq"},
	} {
		t.Run("client/"+tc.name, func(t *testing.T) {
			keys, loadErr := loadClientInnerMLDSA(tc.cfg, tc.tc)
			if tc.wantErr == "" {
				if loadErr != nil || keys != nil {
					t.Fatalf("default client unexpectedly enabled ML-DSA: keys=%v err=%v", keys, loadErr)
				}
				return
			}
			if loadErr == nil || keys != nil || !strings.Contains(loadErr.Error(), tc.wantErr) {
				t.Fatalf("partial client config error = %v, want %q", loadErr, tc.wantErr)
			}
		})
	}
	allowed := map[string]ed25519.PublicKey{}
	for _, tc := range []struct {
		name    string
		cfg     ServerConfig
		tc      TransportConfig
		wantErr string
	}{
		{name: "default off", tc: disabled},
		{name: "identity without client pins", cfg: ServerConfig{MLDSAIdentityFile: seedPath}, tc: enabled, wantErr: "configured together"},
		{name: "client pins without identity", cfg: ServerConfig{MLDSAClients: map[string]string{"0123456789abcdef0123456789abcdef": publicText}}, tc: enabled, wantErr: "configured together"},
		{name: "keys without explicit hybrid flag", cfg: ServerConfig{MLDSAIdentityFile: seedPath, MLDSAClients: map[string]string{"0123456789abcdef0123456789abcdef": publicText}}, tc: disabled, wantErr: "requires lc_inner_hybrid_pq"},
	} {
		t.Run("server/"+tc.name, func(t *testing.T) {
			keys, loadErr := loadServerInnerMLDSA(tc.cfg, tc.tc, allowed)
			if tc.wantErr == "" {
				if loadErr != nil || keys != nil {
					t.Fatalf("default server unexpectedly enabled ML-DSA: keys=%v err=%v", keys, loadErr)
				}
				return
			}
			if loadErr == nil || keys != nil || !strings.Contains(loadErr.Error(), tc.wantErr) {
				t.Fatalf("partial server config error = %v, want %q", loadErr, tc.wantErr)
			}
		})
	}
}
