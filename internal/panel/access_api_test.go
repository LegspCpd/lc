package panel

import (
	"net/http"
	"net/url"
	"testing"
	"time"
)

type updatedClientResponse struct {
	Client clientDTO `json:"client"`
}

func setupAccessAPI(t *testing.T) (*testAPI, string) {
	t.Helper()
	dir := t.TempDir()
	api := newTestAPI(t, dir)
	if status, _, body := api.request(http.MethodPost, "/api/setup", passwordRequest{Password: "correct horse battery staple"}); status != http.StatusCreated {
		t.Fatalf("setup: %d %s", status, body)
	}
	return api, dir
}

func createAccessClient(t *testing.T, api *testAPI, name string) createdResponse {
	t.Helper()
	status, _, body := api.request(http.MethodPost, "/api/clients", map[string]any{"name": name})
	if status != http.StatusCreated {
		t.Fatalf("create client: %d %s", status, body)
	}
	return decodeBody[createdResponse](t, body)
}

func updateAccessClient(t *testing.T, api *testAPI, id string, payload map[string]any) (int, []byte) {
	t.Helper()
	status, _, body := api.request(http.MethodPatch, "/api/clients/"+url.PathEscape(id), payload)
	return status, body
}

func TestClientAccessSettingsValidationAndPersistence(t *testing.T) {
	api, dir := setupAccessAPI(t)
	created := createAccessClient(t, api, "Metered")
	id := created.Client.ID
	if created.Client.MaxDevices != 0 || created.Client.Expired || created.Client.ExpiresAt != nil {
		t.Fatalf("new client must be unlimited and non-expiring: %+v", created.Client)
	}

	target := time.Now().UTC().Add(36 * time.Hour).Truncate(time.Second)
	zone := time.FixedZone("UTC+8", 8*60*60)
	status, body := updateAccessClient(t, api, id, map[string]any{
		"expires_at": target.In(zone).Format(time.RFC3339), "max_devices": 7,
	})
	if status != http.StatusOK {
		t.Fatalf("set access limits: %d %s", status, body)
	}
	updated := decodeBody[updatedClientResponse](t, body).Client
	if updated.ExpiresAt == nil || !updated.ExpiresAt.Equal(target) || updated.ExpiresAt.Location() != time.UTC || updated.Expired || updated.MaxDevices != 7 {
		t.Fatalf("timestamp/limit was not normalized: %+v", updated)
	}
	stored, err := newStore(dir)
	if err != nil {
		t.Fatalf("reload store: %v", err)
	}
	rec, ok := stored.snapshot().Clients[id]
	if !ok || rec.ExpiresAt == nil || !rec.ExpiresAt.Equal(target) || rec.ExpiresAt.Location() != time.UTC || rec.MaxDevices != 7 {
		t.Fatalf("limits were not persisted: %+v", rec)
	}

	// An unrelated rename must preserve both settings.
	status, body = updateAccessClient(t, api, id, map[string]any{"name": "Metered plus"})
	if status != http.StatusOK {
		t.Fatalf("rename: %d %s", status, body)
	}
	renamed := decodeBody[updatedClientResponse](t, body).Client
	if renamed.Name != "Metered plus" || renamed.MaxDevices != 7 || renamed.ExpiresAt == nil || !renamed.ExpiresAt.Equal(target) {
		t.Fatalf("rename lost access settings: %+v", renamed)
	}

	status, body = updateAccessClient(t, api, id, map[string]any{"max_devices": 0, "expires_at": nil})
	if status != http.StatusOK {
		t.Fatalf("clear limits: %d %s", status, body)
	}
	cleared := decodeBody[updatedClientResponse](t, body).Client
	if cleared.MaxDevices != 0 || cleared.ExpiresAt != nil || cleared.Expired {
		t.Fatalf("limits were not cleared: %+v", cleared)
	}

	// Restore nonzero values, then prove every rejected patch is atomic.
	status, body = updateAccessClient(t, api, id, map[string]any{"expires_at": target.Format(time.RFC3339), "max_devices": 3, "name": "Stable"})
	if status != http.StatusOK {
		t.Fatalf("restore limits: %d %s", status, body)
	}
	invalid := []struct {
		name    string
		payload map[string]any
	}{
		{"negative devices", map[string]any{"max_devices": -1}},
		{"too many devices", map[string]any{"max_devices": maxClientDevices + 1}},
		{"string devices", map[string]any{"max_devices": "2"}},
		{"fractional devices", map[string]any{"max_devices": 1.5}},
		{"null devices alone", map[string]any{"max_devices": nil}},
		{"bad timestamp", map[string]any{"expires_at": "not-a-timestamp"}},
		{"missing zone", map[string]any{"expires_at": "2030-01-02T03:04:05"}},
		{"nonexistent month", map[string]any{"expires_at": "2030-13-02T03:04:05Z"}},
		{"numeric timestamp", map[string]any{"expires_at": int64(1893456000)}},
		{"boolean timestamp", map[string]any{"expires_at": true}},
		{"array timestamp", map[string]any{"expires_at": []string{"2030-01-02T03:04:05Z"}}},
		{"too far ahead", map[string]any{"expires_at": time.Now().UTC().Add(101 * 365 * 24 * time.Hour).Format(time.RFC3339)}},
		{"unknown field", map[string]any{"name": "Hacked", "surprise": true}},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			status, body := updateAccessClient(t, api, id, tc.payload)
			if status != http.StatusBadRequest {
				t.Fatalf("invalid patch status = %d, body = %s", status, body)
			}
			rec := api.app.store.snapshot().Clients[id]
			if rec.Name != "Stable" || rec.MaxDevices != 3 || rec.ExpiresAt == nil || !rec.ExpiresAt.Equal(target) {
				t.Fatalf("rejected patch changed state: %+v", rec)
			}
		})
	}
	if status, body = updateAccessClient(t, api, id, map[string]any{}); status != http.StatusBadRequest {
		t.Fatalf("empty patch: %d %s", status, body)
	}
}

func TestClientAccessSettingsDriveLiveAdmission(t *testing.T) {
	api, _ := setupAccessAPI(t)
	created := createAccessClient(t, api, "Live")
	id := created.Client.ID
	first, ok := api.app.traffic.AcquireSession(id)
	if !ok {
		t.Fatal("fresh client could not open its first session")
	}
	second, ok := api.app.traffic.AcquireSession(id)
	if !ok {
		t.Fatal("fresh client could not open its second session")
	}

	status, body := updateAccessClient(t, api, id, map[string]any{"max_devices": 1})
	if status != http.StatusOK {
		t.Fatalf("lower device limit: %d %s", status, body)
	}
	waitPermitClosed(t, second)
	select {
	case <-first.Revoked():
		t.Fatal("lowering the limit revoked the oldest admitted session")
	default:
	}
	if _, ok = api.app.traffic.AcquireSession(id); ok {
		t.Fatal("live admission ignored the lowered limit")
	}

	past := time.Now().UTC().Add(-time.Hour).Truncate(time.Second).Format(time.RFC3339)
	status, body = updateAccessClient(t, api, id, map[string]any{"expires_at": past})
	if status != http.StatusOK {
		t.Fatalf("set past expiry: %d %s", status, body)
	}
	if expired := decodeBody[updatedClientResponse](t, body).Client; !expired.Expired || expired.Expired == false || expired.ExpiresAt == nil {
		t.Fatalf("past expiry was not reflected in DTO: %+v", expired)
	}
	waitPermitClosed(t, first)
	if _, ok = api.app.traffic.AcquireSession(id); ok {
		t.Fatal("live admission ignored expiry")
	}

	status, body = updateAccessClient(t, api, id, map[string]any{"expires_at": nil})
	if status != http.StatusOK {
		t.Fatalf("clear expiry: %d %s", status, body)
	}
	third, ok := api.app.traffic.AcquireSession(id)
	if !ok {
		t.Fatal("clearing expiry did not restore admission")
	}
	if _, ok = api.app.traffic.AcquireSession(id); ok {
		t.Fatal("cleared settings lost the existing device limit")
	}

	status, body = updateAccessClient(t, api, id, map[string]any{"enabled": false})
	if status != http.StatusOK {
		t.Fatalf("disable client: %d %s", status, body)
	}
	select {
	case <-third.Revoked():
		t.Fatal("disabling revoked an already admitted session")
	default:
	}
	if _, ok = api.app.traffic.AcquireSession(id); ok {
		t.Fatal("disabled client opened a new session")
	}
	api.app.traffic.ReleaseSession(third)
	api.app.traffic.ReleaseSession(first)
	api.app.traffic.ReleaseSession(second)
}
