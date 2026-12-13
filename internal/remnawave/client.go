package remnawave

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Client talks to the Remnawave v3 HTTP API using a Bearer API token.
type Client struct {
	baseURL string
	token   string
	http    *http.Client
}

// NewClient creates a Remnawave API client.
func NewClient(baseURL, apiToken string) *Client {
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		token:   apiToken,
		http:    &http.Client{Timeout: 20 * time.Second},
	}
}

type apiEnvelope[T any] struct {
	Response T `json:"response"`
}

type KeygenResponse struct {
	SecretKey string `json:"secretKey"`
	PubKey    string `json:"pubKey"`
}

type X25519Keypair struct {
	PublicKey  string `json:"publicKey"`
	PrivateKey string `json:"privateKey"`
}

type x25519Response struct {
	Keypairs []X25519Keypair `json:"keypairs"`
}

type Inbound struct {
	UUID        string `json:"uuid"`
	ProfileUUID string `json:"profileUuid"`
	Tag         string `json:"tag"`
	Type        string `json:"type"`
	Network     string `json:"network"`
	Security    string `json:"security"`
	Port        int    `json:"port"`
}

type ConfigProfile struct {
	UUID     string    `json:"uuid"`
	Name     string    `json:"name"`
	Inbounds []Inbound `json:"inbounds"`
}

type configProfilesList struct {
	Total          int             `json:"total"`
	ConfigProfiles []ConfigProfile `json:"configProfiles"`
}

type Node struct {
	UUID              string `json:"uuid"`
	Name              string `json:"name"`
	Address           string `json:"address"`
	Port              int    `json:"port"`
	CountryCode       string `json:"countryCode"`
	IsConnected       bool   `json:"isConnected"`
	IsDisabled        bool   `json:"isDisabled"`
	LastStatusMessage string `json:"lastStatusMessage"`
}

type NodeConfigProfileRef struct {
	ActiveConfigProfileUUID string   `json:"activeConfigProfileUuid"`
	ActiveInbounds          []string `json:"activeInbounds"`
}

type CreateNodeReq struct {
	Name          string               `json:"name"`
	Address       string               `json:"address"`
	Port          int                  `json:"port"`
	CountryCode   string               `json:"countryCode"`
	ConfigProfile NodeConfigProfileRef `json:"configProfile"`
}

type HostInboundRef struct {
	ConfigProfileUUID        string `json:"configProfileUuid"`
	ConfigProfileInboundUUID string `json:"configProfileInboundUuid"`
}

type CreateHostReq struct {
	Inbound       HostInboundRef `json:"inbound"`
	Remark        string         `json:"remark"`
	Address       string         `json:"address"`
	Port          int            `json:"port"`
	Fingerprint   string         `json:"fingerprint,omitempty"`
	SecurityLayer string         `json:"securityLayer"`
}

type Host struct {
	UUID       string `json:"uuid"`
	Remark     string `json:"remark"`
	Address    string `json:"address"`
	Port       int    `json:"port"`
	IsDisabled bool   `json:"isDisabled"`
}

type InternalSquad struct {
	UUID     string    `json:"uuid"`
	Name     string    `json:"name"`
	Inbounds []Inbound `json:"inbounds"`
}

type internalSquadsList struct {
	Total          int             `json:"total"`
	InternalSquads []InternalSquad `json:"internalSquads"`
}

func (c *Client) do(ctx context.Context, method, path string, body any, out any) error {
	var bodyReader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("marshal request: %w", err)
		}
		bodyReader = bytes.NewReader(b)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bodyReader)
	if err != nil {
		return fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("%s %s: %w", method, path, err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return fmt.Errorf("read response %s %s: %w", method, path, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(raw))
		if len(msg) > 300 {
			msg = msg[:300] + "..."
		}
		return fmt.Errorf("%s %s returned HTTP %d: %s", method, path, resp.StatusCode, msg)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("decode %s %s: %w", method, path, err)
		}
	}
	return nil
}

// GetKeygen fetches a freshly generated Remnawave node SECRET_KEY payload.
func (c *Client) GetKeygen(ctx context.Context) (string, error) {
	var env apiEnvelope[KeygenResponse]
	if err := c.do(ctx, http.MethodGet, "/api/keygen", nil, &env); err != nil {
		return "", err
	}
	if env.Response.SecretKey == "" {
		return "", fmt.Errorf("/api/keygen returned empty secretKey")
	}
	return env.Response.SecretKey, nil
}

// GenerateX25519 requests a fresh X25519 keypair from Remnawave for Reality.
func (c *Client) GenerateX25519(ctx context.Context) (X25519Keypair, error) {
	var env apiEnvelope[x25519Response]
	if err := c.do(ctx, http.MethodGet, "/api/system/tools/x25519/generate", nil, &env); err != nil {
		return X25519Keypair{}, err
	}
	if len(env.Response.Keypairs) == 0 {
		return X25519Keypair{}, fmt.Errorf("/api/system/tools/x25519/generate returned no keypairs")
	}
	return env.Response.Keypairs[0], nil
}

// ListNodes returns all nodes registered in the panel.
func (c *Client) ListNodes(ctx context.Context) ([]Node, error) {
	var env apiEnvelope[[]Node]
	if err := c.do(ctx, http.MethodGet, "/api/nodes", nil, &env); err != nil {
		return nil, err
	}
	return env.Response, nil
}

// GetNode fetches a single node by UUID.
func (c *Client) GetNode(ctx context.Context, uuid string) (*Node, error) {
	var env apiEnvelope[Node]
	if err := c.do(ctx, http.MethodGet, "/api/nodes/"+uuid, nil, &env); err != nil {
		return nil, err
	}
	return &env.Response, nil
}

// CreateNode creates a new node attached to a config profile and inbound(s).
func (c *Client) CreateNode(ctx context.Context, req CreateNodeReq) (*Node, error) {
	var env apiEnvelope[Node]
	if err := c.do(ctx, http.MethodPost, "/api/nodes", req, &env); err != nil {
		return nil, err
	}
	return &env.Response, nil
}

// ListConfigProfiles lists all Xray config profiles.
func (c *Client) ListConfigProfiles(ctx context.Context) ([]ConfigProfile, error) {
	var env apiEnvelope[configProfilesList]
	if err := c.do(ctx, http.MethodGet, "/api/config-profiles", nil, &env); err != nil {
		return nil, err
	}
	return env.Response.ConfigProfiles, nil
}

// CreateConfigProfile creates a new Xray config profile in Remnawave.
func (c *Client) CreateConfigProfile(ctx context.Context, name string, cfg map[string]any) (*ConfigProfile, error) {
	payload := map[string]any{
		"name":   name,
		"config": cfg,
	}
	var env apiEnvelope[ConfigProfile]
	if err := c.do(ctx, http.MethodPost, "/api/config-profiles", payload, &env); err != nil {
		return nil, err
	}
	return &env.Response, nil
}

// ListHosts lists all hosts in the panel.
func (c *Client) ListHosts(ctx context.Context) ([]Host, error) {
	var env apiEnvelope[[]Host]
	if err := c.do(ctx, http.MethodGet, "/api/hosts", nil, &env); err != nil {
		return nil, err
	}
	return env.Response, nil
}

// CreateHost creates a subscription host linked to a config profile inbound.
func (c *Client) CreateHost(ctx context.Context, req CreateHostReq) (*Host, error) {
	var env apiEnvelope[Host]
	if err := c.do(ctx, http.MethodPost, "/api/hosts", req, &env); err != nil {
		return nil, err
	}
	return &env.Response, nil
}

// ListInternalSquads lists all internal squads.
func (c *Client) ListInternalSquads(ctx context.Context) ([]InternalSquad, error) {
	var env apiEnvelope[internalSquadsList]
	if err := c.do(ctx, http.MethodGet, "/api/internal-squads", nil, &env); err != nil {
		return nil, err
	}
	return env.Response.InternalSquads, nil
}

// AddInboundToSquad ensures inboundUUID is attached to the named internal squad without removing existing inbounds.
func (c *Client) AddInboundToSquad(ctx context.Context, squadName, inboundUUID string) error {
	squads, err := c.ListInternalSquads(ctx)
	if err != nil {
		return err
	}
	var target *InternalSquad
	for i := range squads {
		if squads[i].Name == squadName {
			target = &squads[i]
			break
		}
	}
	if target == nil && len(squads) > 0 {
		target = &squads[0]
	}
	if target == nil {
		return fmt.Errorf("no internal squad %q found in panel", squadName)
	}

	inbounds := make([]string, 0, len(target.Inbounds)+1)
	for _, inb := range target.Inbounds {
		if inb.UUID == inboundUUID {
			return nil // already attached
		}
		inbounds = append(inbounds, inb.UUID)
	}
	inbounds = append(inbounds, inboundUUID)

	payload := map[string]any{
		"uuid":     target.UUID,
		"inbounds": inbounds,
	}
	return c.do(ctx, http.MethodPatch, "/api/internal-squads", payload, nil)
}

// GenerateShortID creates a random 8-byte (16 hex char) Reality shortId.
func GenerateShortID() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate shortId: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// BuildRealityProfileConfig builds a VLESS + XHTTP + Reality Xray profile matching the US/DE reference setup.
func BuildRealityProfileConfig(inboundTag, domain, path, privateKey, shortID string) map[string]any {
	return map[string]any{
		"log": map[string]any{
			"loglevel": "warning",
		},
		"routing": map[string]any{
			"rules": []map[string]any{
				{
					"type":        "field",
					"ip":          []string{"geoip:private"},
					"outboundTag": "block",
				},
				{
					"type":        "field",
					"protocol":    []string{"bittorrent"},
					"outboundTag": "block",
				},
			},
		},
		"inbounds": []map[string]any{
			{
				"tag":      inboundTag,
				"port":     443,
				"listen":   "0.0.0.0",
				"protocol": "vless",
				"settings": map[string]any{
					"clients":    []any{},
					"decryption": "none",
				},
				"sniffing": map[string]any{
					"enabled":      true,
					"destOverride": []string{"http", "tls", "quic"},
				},
				"streamSettings": map[string]any{
					"network":  "xhttp",
					"security": "reality",
					"xhttpSettings": map[string]any{
						"mode": "auto",
						"path": path,
					},
					"realitySettings": map[string]any{
						"xver":        0,
						"target":      "127.0.0.1:8443",
						"shortIds":    []string{shortID},
						"privateKey":  privateKey,
						"serverNames": []string{domain},
					},
				},
			},
		},
		"outbounds": []map[string]any{
			{
				"tag":      "direct",
				"protocol": "freedom",
			},
			{
				"tag":      "block",
				"protocol": "blackhole",
			},
		},
	}
}
