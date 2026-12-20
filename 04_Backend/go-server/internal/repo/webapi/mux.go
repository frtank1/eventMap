package webapi

import (
	"bytes"
	"context"
	"crypto"
	"crypto/hmac"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/usecase"
)

// Mux is the video provider: direct uploads, signed playback (RS256 tokens) and webhooks.
// Credentials and provider answers never go into errors or logs.
type Mux struct {
	TokenID, TokenSecret, WebhookSecret, SigningKeyID string
	SigningKey                                        *rsa.PrivateKey // nil when the key is missing or broken
	Endpoint                                          string
	Client                                            *http.Client
	Now                                               func() time.Time
}

var _ usecase.MuxGateway = (*Mux)(nil)

func NewMux(tokenID, tokenSecret, webhookSecret, signingKeyID, signingKey string) *Mux {
	m := &Mux{TokenID: tokenID, TokenSecret: tokenSecret, WebhookSecret: webhookSecret, SigningKeyID: signingKeyID,
		Endpoint: "https://api.mux.com", Client: &http.Client{Timeout: 30 * time.Second}, Now: time.Now}
	m.SigningKey, _ = ParseMuxKey(signingKey)
	return m
}

// ParseMuxKey: the Mux dashboard gives a base64-encoded PEM; a raw PEM works too, PKCS#1 or PKCS#8.
func ParseMuxKey(raw string) (*rsa.PrivateKey, error) {
	s := strings.ReplaceAll(strings.TrimSpace(raw), `\n`, "\n")
	if !strings.HasPrefix(s, "-----BEGIN") {
		decoded, err := base64.StdEncoding.DecodeString(s)
		if err != nil {
			return nil, err
		}
		s = string(decoded)
	}
	return ParseRSAKey(s)
}

func (m *Mux) Configured() bool {
	return m.TokenID != "" && m.TokenSecret != "" && m.WebhookSecret != "" && m.SigningKeyID != "" && m.SigningKey != nil
}

func providerFailure() error {
	return usecase.Fail(502, "VIDEO_PROVIDER_ERROR", "Видеосервис временно недоступен. Повторите позже")
}

func (m *Mux) CreateUpload(ctx context.Context, mediaID string) (entity.MuxUpload, error) {
	if !m.Configured() {
		return entity.MuxUpload{}, usecase.Fail(503, "VIDEO_OFF", "Видеосервис не настроен")
	}
	body, _ := json.Marshal(map[string]any{"timeout": 3600, "new_asset_settings": map[string]any{
		"playback_policies": []string{"signed"}, "video_quality": "basic", "passthrough": mediaID}})
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(m.Endpoint, "/")+"/video/v1/uploads", bytes.NewReader(body))
	req.SetBasicAuth(m.TokenID, m.TokenSecret)
	req.Header.Set("Content-Type", "application/json")
	resp, err := m.Client.Do(req)
	if err != nil {
		return entity.MuxUpload{}, providerFailure()
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		return entity.MuxUpload{}, providerFailure()
	}
	var out struct {
		Data struct{ ID, URL string } `json:"data"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out) != nil || out.Data.ID == "" {
		return entity.MuxUpload{}, providerFailure()
	}
	if u, err := url.Parse(out.Data.URL); err != nil || u.Scheme != "https" {
		return entity.MuxUpload{}, providerFailure()
	}
	return entity.MuxUpload{ID: out.Data.ID, URL: out.Data.URL}, nil
}

// Playback turns a ready Mux media into signed stream and thumbnail URLs valid for an hour.
func (m *Mux) Playback(md entity.Media) entity.Media {
	if md.Provider != "mux" {
		return md
	}
	if md.Status != "ready" || md.PlaybackID == nil || strings.TrimSpace(*md.PlaybackID) == "" {
		md.URL, md.ThumbnailURL = "", nil
		return md
	}
	if m.SigningKey == nil || m.SigningKeyID == "" {
		md.URL, md.ThumbnailURL, md.Status = "", nil, "unavailable"
		return md
	}
	id := *md.PlaybackID
	thumb := "https://image.mux.com/" + id + "/thumbnail.jpg?token=" + m.token(id, "t")
	md.URL, md.ThumbnailURL = "https://stream.mux.com/"+id+".m3u8?token="+m.token(id, "v"), &thumb
	return md
}

func (m *Mux) token(id, audience string) string {
	header, _ := json.Marshal(struct {
		Alg string `json:"alg"`
		Typ string `json:"typ"`
		Kid string `json:"kid"`
	}{"RS256", "JWT", m.SigningKeyID})
	claims, _ := json.Marshal(struct {
		Sub   string `json:"sub"`
		Aud   string `json:"aud"`
		Kid   string `json:"kid"`
		Exp   int64  `json:"exp"`
		Width int    `json:"width,omitempty"`
	}{id, audience, m.SigningKeyID, m.Now().Unix() + 3600, map[bool]int{true: 480}[audience == "t"]})
	input := b64(header) + "." + b64(claims)
	sum := sha256.Sum256([]byte(input))
	sig, _ := rsa.SignPKCS1v15(nil, m.SigningKey, crypto.SHA256, sum[:])
	return input + "." + b64(sig)
}

// VerifySignature checks a mux-signature header "t=<unix>,v1=<hex hmac>" within 5 minutes.
func VerifySignature(body []byte, header, secret string, now int64) bool {
	if header == "" || secret == "" {
		return false
	}
	var ts []string
	var sigs []string
	for _, f := range strings.Split(header, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(f), "=")
		if !ok {
			continue
		}
		switch k {
		case "t":
			ts = append(ts, v)
		case "v1":
			sigs = append(sigs, v)
		}
	}
	if len(ts) != 1 {
		return false
	}
	t, err := strconv.ParseInt(ts[0], 10, 64)
	if err != nil || t < now-300 || t > now+300 {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(ts[0] + "."))
	mac.Write(body)
	want := mac.Sum(nil)
	for _, s := range sigs {
		got, err := hex.DecodeString(s)
		if err == nil && len(s) == 64 && subtle.ConstantTimeCompare(want, got) == 1 {
			return true
		}
	}
	return false
}

func (m *Mux) VerifyWebhook(body []byte, signature string) (entity.MuxEvent, error) {
	if m.WebhookSecret == "" {
		return entity.MuxEvent{}, usecase.Fail(503, "VIDEO_OFF", "Webhook не настроен")
	}
	if !VerifySignature(body, signature, m.WebhookSecret, m.Now().Unix()) {
		return entity.MuxEvent{}, usecase.Fail(401, "BAD_SIGNATURE", "Недействительная подпись webhook")
	}
	e, ok := ParseMuxEvent(body)
	if !ok {
		return entity.MuxEvent{}, usecase.Fail(400, "BAD_WEBHOOK", "Неверный формат webhook")
	}
	return e, nil
}

// prim reads a JSON primitive as text, like Kotlin's contentOrNull (null and objects are absent).
func prim(raw json.RawMessage) *string {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return nil
	}
	switch x := v.(type) {
	case string:
		return &x
	case float64, bool:
		s := strings.TrimSpace(string(raw))
		return &s
	}
	return nil
}

// ParseMuxEvent reads the fields the upload state needs; false for anything malformed.
func ParseMuxEvent(body []byte) (entity.MuxEvent, bool) {
	var root map[string]json.RawMessage
	if json.Unmarshal(body, &root) != nil {
		return entity.MuxEvent{}, false
	}
	typ, id := prim(root["type"]), prim(root["id"])
	var data map[string]json.RawMessage
	if typ == nil || id == nil || len(*id) == 0 || len(*id) > 255 || json.Unmarshal(root["data"], &data) != nil || data == nil {
		return entity.MuxEvent{}, false
	}
	e := entity.MuxEvent{ID: *id, Type: *typ}
	e.MediaID = prim(data["passthrough"])
	if e.MediaID == nil {
		var settings map[string]json.RawMessage
		if json.Unmarshal(data["new_asset_settings"], &settings) == nil {
			e.MediaID = prim(settings["passthrough"])
		}
	}
	if strings.HasPrefix(*typ, "video.asset.") {
		e.UploadID, e.AssetID = prim(data["upload_id"]), prim(data["id"])
	} else {
		e.UploadID, e.AssetID = prim(data["id"]), prim(data["asset_id"])
	}
	var ids []map[string]json.RawMessage
	if raw, ok := data["playback_ids"]; ok && string(raw) != "null" {
		if json.Unmarshal(raw, &ids) != nil {
			return entity.MuxEvent{}, false
		}
		for _, p := range ids {
			if pol := prim(p["policy"]); pol != nil && *pol == "signed" {
				e.PlaybackID = prim(p["id"])
				break
			}
		}
	}
	if d := prim(data["duration"]); d != nil {
		if f, err := strconv.ParseFloat(*d, 64); err == nil {
			e.Duration = &f
		}
	}
	return e, true
}
