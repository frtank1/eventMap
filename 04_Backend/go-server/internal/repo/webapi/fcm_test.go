package webapi_test

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/frtank1/eventmap/backend/internal/repo/webapi"
	"github.com/frtank1/eventmap/backend/internal/usecase/usecasetest"
)

// A fake Google: the OAuth token endpoint checks the service-account JWT signature; the send
// endpoint answers 404 for a dead token.
func TestFCMSendsWithServiceAccount(t *testing.T) {
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	der, _ := x509.MarshalPKCS8PrivateKey(key)
	pemKey := strings.ReplaceAll(string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})), "\n", `\n`)

	var mu sync.Mutex
	var oauthCalls int
	var sent []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/token":
			oauthCalls++
			_ = r.ParseForm()
			parts := strings.Split(r.PostForm.Get("assertion"), ".")
			sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
			sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
			claims, _ := base64.RawURLEncoding.DecodeString(parts[1])
			if rsa.VerifyPKCS1v15(&key.PublicKey, crypto.SHA256, sum[:], sig) != nil ||
				!strings.Contains(string(claims), `"iss":"svc@p.iam"`) || r.PostForm.Get("grant_type") != "urn:ietf:params:oauth:grant-type:jwt-bearer" {
				w.WriteHeader(401)
				return
			}
			_, _ = io.WriteString(w, `{"access_token":"ya29","expires_in":3600}`)
		case "/v1/projects/proj/messages:send":
			if r.Header.Get("Authorization") != "Bearer ya29" {
				w.WriteHeader(401)
				return
			}
			var m map[string]any
			_ = json.NewDecoder(r.Body).Decode(&m)
			msg := m["message"].(map[string]any)
			if msg["token"] == "dead" {
				w.WriteHeader(404)
				return
			}
			sent = append(sent, msg)
		default:
			w.WriteHeader(500)
		}
	}))
	defer srv.Close()

	devices := usecasetest.NewDevices()
	ctx := context.Background()
	_ = devices.Register(ctx, "u1", "phone", "android")
	_ = devices.Register(ctx, "u1", "dead", "ios")
	f, err := webapi.NewFCM("proj", "svc@p.iam", pemKey, devices)
	if err != nil {
		t.Fatal(err)
	}
	f.TokenURL, f.SendBase = srv.URL+"/token", srv.URL
	n, err := f.SendToUser(ctx, "u1", "Привет", "Тело", map[string]string{"eventId": "e1"})
	if err != nil || n != 1 {
		t.Fatalf("sent %d %v", n, err)
	}
	if _, ok := devices.Owner["dead"]; ok {
		t.Fatal("a token FCM no longer knows is deleted")
	}
	notif := sent[0]["notification"].(map[string]any)
	if notif["title"] != "Привет" || sent[0]["data"].(map[string]any)["eventId"] != "e1" {
		t.Fatalf("message %+v", sent[0])
	}
	_, _ = f.SendToUser(ctx, "u1", "Ещё", "раз", nil)
	if oauthCalls != 1 || len(sent) != 2 || sent[1]["data"] != nil {
		t.Fatalf("the access token is cached: %d oauth calls, %d sent", oauthCalls, len(sent))
	}
	f.Now = func() time.Time { return time.Now().Add(time.Hour) }
	_, _ = f.SendToUser(ctx, "u1", "Через час", "", nil)
	if oauthCalls != 2 {
		t.Fatal("an expired access token is renewed")
	}
	if n, err := f.SendToUser(ctx, "nobody", "x", "y", nil); n != 0 || err != nil {
		t.Fatal("no devices, nothing to send")
	}
}

func TestFCMOffWithoutSettings(t *testing.T) {
	f, err := webapi.NewFCM("", "", "", usecasetest.NewDevices())
	if err != nil || f != nil {
		t.Fatal("no settings: push is off, not an error")
	}
	if n, err := f.SendToUser(context.Background(), "u", "t", "b", nil); n != 0 || err != nil {
		t.Fatal("a nil sender is a no-op")
	}
	if _, err := webapi.NewFCM("p", "e", "not a key", usecasetest.NewDevices()); err == nil {
		t.Fatal("a broken key fails at start, not at the first push")
	}
}
