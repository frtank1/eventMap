package webapi_test

import (
	"context"
	"crypto"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/repo/webapi"
	"github.com/frtank1/eventmap/backend/internal/usecase"
)

func muxSig(body, secret string, ts int64) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(itoa(ts) + "." + body))
	return hex.EncodeToString(m.Sum(nil))
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func TestMuxWebhookSignature(t *testing.T) {
	body, now := `{"type":"video.asset.ready"}`, int64(1_800_000_000)
	good := muxSig(body, "s", now)
	for _, c := range []struct {
		header string
		ok     bool
	}{
		{"t=" + itoa(now) + ",v1=" + good, true},
		{"t=" + itoa(now) + ",v1=00,v1=" + strings.ToUpper(good), true}, // any matching v1, hex case free
		{"t=" + itoa(now-301) + ",v1=" + muxSig(body, "s", now-301), false},
		{"t=" + itoa(now) + ",t=" + itoa(now) + ",v1=" + good, false}, // exactly one timestamp
		{"t=" + itoa(now) + ",v1=" + muxSig(body, "other", now), false},
		{"v1=" + good, false},
		{"", false},
	} {
		if webapi.VerifySignature([]byte(body), c.header, "s", now) != c.ok {
			t.Errorf("%q: want %v", c.header, c.ok)
		}
	}
}

func TestMuxEventParsing(t *testing.T) {
	e, ok := webapi.ParseMuxEvent([]byte(`{"type":"video.asset.ready","id":"ev1","data":{"id":"as1","upload_id":"up1",
		"passthrough":"mux-1","duration":12.5,"playback_ids":[{"id":"pub","policy":"public"},{"id":"sig","policy":"signed"}]}}`))
	if !ok || *e.AssetID != "as1" || *e.UploadID != "up1" || *e.MediaID != "mux-1" || *e.PlaybackID != "sig" || *e.Duration != 12.5 {
		t.Fatalf("%+v", e)
	}
	e, ok = webapi.ParseMuxEvent([]byte(`{"type":"video.upload.asset_created","id":"ev2","data":{"id":"up1","asset_id":"as1",
		"new_asset_settings":{"passthrough":"mux-2"}}}`))
	if !ok || *e.UploadID != "up1" || *e.AssetID != "as1" || *e.MediaID != "mux-2" || e.PlaybackID != nil || e.Duration != nil {
		t.Fatalf("%+v", e)
	}
	for _, bad := range []string{`[]`, `{"type":"x","data":{}}`, `{"type":"x","id":"","data":{}}`, `{"type":"x","id":"e"}`,
		`{"type":"x","id":"` + strings.Repeat("a", 256) + `","data":{}}`} {
		if _, ok := webapi.ParseMuxEvent([]byte(bad)); ok {
			t.Errorf("accepted %s", bad)
		}
	}
}

func TestMuxPlaybackAndUploads(t *testing.T) {
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	pkcs1 := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	m := webapi.NewMux("tid", "tsecret", "whsec", "kid1", base64.StdEncoding.EncodeToString(pkcs1))
	if !m.Configured() {
		t.Fatal("a base64 PKCS#1 key from the Mux dashboard is accepted")
	}
	m.Now = func() time.Time { return time.Unix(1_800_000_000, 0) }
	pb := "pb1"
	ready := m.Playback(entity.Media{Provider: "mux", Status: "ready", PlaybackID: &pb})
	if !strings.HasPrefix(ready.URL, "https://stream.mux.com/pb1.m3u8?token=") || !strings.HasPrefix(*ready.ThumbnailURL, "https://image.mux.com/pb1/thumbnail.jpg?token=") {
		t.Fatalf("%+v", ready)
	}
	tok := strings.SplitN(ready.URL, "token=", 2)[1]
	parts := strings.Split(tok, ".")
	sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if rsa.VerifyPKCS1v15(&key.PublicKey, crypto.SHA256, sum[:], sig) != nil {
		t.Fatal("the stream token is signed with the signing key")
	}
	h, _ := base64.RawURLEncoding.DecodeString(parts[0])
	c, _ := base64.RawURLEncoding.DecodeString(parts[1])
	if string(h) != `{"alg":"RS256","typ":"JWT","kid":"kid1"}` || string(c) != `{"sub":"pb1","aud":"v","kid":"kid1","exp":1800003600}` {
		t.Fatalf("%s %s", h, c)
	}
	tc, _ := base64.RawURLEncoding.DecodeString(strings.Split(strings.SplitN(*ready.ThumbnailURL, "token=", 2)[1], ".")[1])
	if string(tc) != `{"sub":"pb1","aud":"t","kid":"kid1","exp":1800003600,"width":480}` {
		t.Fatalf("%s", tc)
	}
	if p := m.Playback(entity.Media{Provider: "mux", Status: "processing", URL: "x"}); p.URL != "" || p.ThumbnailURL != nil {
		t.Fatal("not ready: no links")
	}
	if p := m.Playback(entity.Media{Provider: "storage", URL: "https://x"}); p.URL != "https://x" {
		t.Fatal("storage media pass through")
	}
	broken := webapi.NewMux("tid", "tsecret", "whsec", "kid1", "garbage")
	if broken.Configured() || broken.Playback(entity.Media{Provider: "mux", Status: "ready", PlaybackID: &pb}).Status != "unavailable" {
		t.Fatal("a broken signing key turns Mux off and marks ready media unavailable")
	}

	var got map[string]any
	answer := `{"data":{"id":"up1","url":"https://storage.mux.test/up1"}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, _ := r.BasicAuth(); u != "tid" || p != "tsecret" || r.URL.Path != "/video/v1/uploads" {
			w.WriteHeader(401)
			return
		}
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &got)
		_, _ = io.WriteString(w, answer)
	}))
	defer srv.Close()
	m.Endpoint = srv.URL
	up, err := m.CreateUpload(context.Background(), "mux-1")
	settings, _ := got["new_asset_settings"].(map[string]any)
	if err != nil || up.ID != "up1" || got["timeout"] != 3600.0 || settings["passthrough"] != "mux-1" ||
		settings["video_quality"] != "basic" || settings["playback_policies"].([]any)[0] != "signed" {
		t.Fatalf("%+v %v %v", up, err, got)
	}
	answer = `{"data":{"id":"up1","url":"http://insecure"}}`
	var f *usecase.MediaFailure
	if _, err := m.CreateUpload(context.Background(), "mux-1"); !errors.As(err, &f) || f.Code != "VIDEO_PROVIDER_ERROR" {
		t.Fatal("only https upload URLs")
	}
	if _, err := m.VerifyWebhook([]byte("{}"), "t=1,v1=00"); !errors.As(err, &f) || f.Code != "BAD_SIGNATURE" {
		t.Fatal(err)
	}
	off := webapi.NewMux("", "", "", "", "")
	if _, err := off.VerifyWebhook([]byte("{}"), ""); !errors.As(err, &f) || f.Status != 503 {
		t.Fatal(err)
	}
}
