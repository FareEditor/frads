package remnawave

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestClientEndpoints(t *testing.T) {
	var patchedInbounds []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/keygen":
			_ = json.NewEncoder(w).Encode(map[string]any{"response": map[string]any{"secretKey": "BASE64_KEY"}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/system/tools/x25519/generate":
			_ = json.NewEncoder(w).Encode(map[string]any{"response": map[string]any{
				"keypairs": []map[string]string{{"publicKey": "pub1", "privateKey": "priv1"}},
			}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/internal-squads":
			_ = json.NewEncoder(w).Encode(map[string]any{"response": map[string]any{
				"total": 1,
				"internalSquads": []map[string]any{
					{
						"uuid":     "sq-1",
						"name":     "Default-Squad",
						"inbounds": []map[string]any{{"uuid": "inb-old"}},
					},
				},
			}})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/internal-squads":
			var body struct {
				UUID     string   `json:"uuid"`
				Inbounds []string `json:"inbounds"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			patchedInbounds = body.Inbounds
			_ = json.NewEncoder(w).Encode(map[string]any{"response": map[string]any{"uuid": body.UUID}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "test-token")
	ctx := context.Background()

	sk, err := c.GetKeygen(ctx)
	if err != nil || sk != "BASE64_KEY" {
		t.Fatalf("GetKeygen: got %q, %v", sk, err)
	}

	kp, err := c.GenerateX25519(ctx)
	if err != nil || kp.PrivateKey != "priv1" || kp.PublicKey != "pub1" {
		t.Fatalf("GenerateX25519: got %+v, %v", kp, err)
	}

	if err := c.AddInboundToSquad(ctx, "Default-Squad", "inb-new"); err != nil {
		t.Fatalf("AddInboundToSquad: %v", err)
	}
	if len(patchedInbounds) != 2 || patchedInbounds[0] != "inb-old" || patchedInbounds[1] != "inb-new" {
		t.Fatalf("unexpected patched inbounds: %v", patchedInbounds)
	}
}

func TestBuildRealityProfileConfig(t *testing.T) {
	sid, err := GenerateShortID()
	if err != nil || len(sid) != 16 {
		t.Fatalf("GenerateShortID: got %q, %v", sid, err)
	}
	cfg := BuildRealityProfileConfig("VLESS_XHTTP_REALITY_SE", "se.example.com", "/api/v2/feed", "privkey", sid)
	inbounds, ok := cfg["inbounds"].([]map[string]any)
	if !ok || len(inbounds) != 1 {
		t.Fatalf("expected 1 inbound, got %#v", cfg["inbounds"])
	}
	if inbounds[0]["tag"] != "VLESS_XHTTP_REALITY_SE" {
		t.Fatalf("unexpected tag: %v", inbounds[0]["tag"])
	}
}
