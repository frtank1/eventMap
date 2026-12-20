package webapi

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/frtank1/eventmap/backend/internal/usecase"
)

// FCM sends push through Firebase Cloud Messaging HTTP v1 (iOS tokens go through FCM as well).
// No Firebase SDK: a service-account RS256 JWT is exchanged for an OAuth2 access token, cached
// until a minute before it expires. Without FCM_* settings every send is a no-op returning 0.
type FCM struct {
	ProjectID, ClientEmail string
	Key                    *rsa.PrivateKey
	Tokens                 usecase.DeviceTokenRepo
	Client                 *http.Client
	Now                    func() time.Time
	TokenURL, SendBase     string // Google endpoints; tests point them at a fake

	mu        sync.Mutex
	access    string
	expiresAt time.Time
}

var _ usecase.Pusher = (*FCM)(nil)

// NewFCM returns nil when push is not configured (callers treat a nil Pusher as off).
func NewFCM(projectID, clientEmail, privateKeyPEM string, tokens usecase.DeviceTokenRepo) (*FCM, error) {
	if projectID == "" || clientEmail == "" || privateKeyPEM == "" {
		return nil, nil
	}
	key, err := ParseRSAKey(privateKeyPEM)
	if err != nil {
		return nil, fmt.Errorf("FCM_PRIVATE_KEY: %w", err)
	}
	return &FCM{ //nolint:gosec // G101: these are Google's public endpoints, the key is parsed above
		ProjectID: projectID, ClientEmail: clientEmail, Key: key, Tokens: tokens,
		Client: &http.Client{Timeout: 10 * time.Second}, Now: time.Now,
		TokenURL: "https://oauth2.googleapis.com/token", SendBase: "https://fcm.googleapis.com"}, nil
}

// ParseRSAKey reads a PKCS#8 (or PKCS#1) PEM key; "\n" written as two characters in an env
// variable is accepted, as in the service-account JSON.
func ParseRSAKey(s string) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(strings.ReplaceAll(s, `\n`, "\n")))
	if block == nil {
		return nil, errors.New("no PEM block")
	}
	if k, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		if rk, ok := k.(*rsa.PrivateKey); ok {
			return rk, nil
		}
		return nil, errors.New("not an RSA key")
	}
	return x509.ParsePKCS1PrivateKey(block.Bytes)
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func (f *FCM) accessToken(ctx context.Context) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := f.Now()
	if f.access != "" && now.Before(f.expiresAt) {
		return f.access, nil
	}
	claims, _ := json.Marshal(map[string]any{
		"iss": f.ClientEmail, "scope": "https://www.googleapis.com/auth/firebase.messaging",
		"aud": "https://oauth2.googleapis.com/token", "iat": now.Unix(), "exp": now.Unix() + 3600,
	})
	input := b64([]byte(`{"alg":"RS256","typ":"JWT"}`)) + "." + b64(claims)
	sum := sha256.Sum256([]byte(input))
	sig, err := rsa.SignPKCS1v15(nil, f.Key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	form := url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"}, "assertion": {input + "." + b64(sig)}}
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, f.TokenURL, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := f.Client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		return "", fmt.Errorf("fcm oauth: %s", resp.Status)
	}
	var tok struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&tok); err != nil || tok.AccessToken == "" {
		return "", errors.New("fcm oauth: no access_token")
	}
	if tok.ExpiresIn == 0 {
		tok.ExpiresIn = 3600
	}
	f.access, f.expiresAt = tok.AccessToken, now.Add(time.Duration(tok.ExpiresIn-60)*time.Second)
	return f.access, nil
}

// SendToUser pushes to every device of the user. A token FCM reports as gone (404) is deleted,
// so dead devices stop costing a request each time (Kotlin kept them).
func (f *FCM) SendToUser(ctx context.Context, userID, title, body string, data map[string]string) (int, error) {
	if f == nil {
		return 0, nil
	}
	tokens, err := f.Tokens.TokensFor(ctx, userID)
	if err != nil || len(tokens) == 0 {
		return 0, err
	}
	access, err := f.accessToken(ctx)
	if err != nil {
		return 0, err
	}
	sent := 0
	for _, t := range tokens {
		msg := map[string]any{"token": t, "notification": map[string]string{"title": title, "body": body}}
		if len(data) > 0 {
			msg["data"] = data
		}
		payload, _ := json.Marshal(map[string]any{"message": msg})
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost,
			f.SendBase+"/v1/projects/"+url.PathEscape(f.ProjectID)+"/messages:send", bytes.NewReader(payload))
		req.Header.Set("Authorization", "Bearer "+access)
		req.Header.Set("Content-Type", "application/json")
		resp, err := f.Client.Do(req)
		if err != nil {
			continue
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
		_ = resp.Body.Close()
		switch {
		case resp.StatusCode/100 == 2:
			sent++
		case resp.StatusCode == http.StatusNotFound:
			_ = f.Tokens.Delete(ctx, t)
		}
	}
	return sent, nil
}
