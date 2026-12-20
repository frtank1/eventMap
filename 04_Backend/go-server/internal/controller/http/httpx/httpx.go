// Package httpx is the shared kernel of every handler: answers, errors, admin key,
// client address, request bodies and rate limits. It mirrors the Kotlin server's
// RequestGuards.kt and StatusPages, so clients see the same status codes and bodies.
package httpx

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/frtank1/eventmap/backend/pkg/kjson"
)

// ErrorBody is {"error":{"code":..,"message":..}}, the Kotlin ErrorResponse.
type ErrorBody struct {
	Error ErrorDetail `json:"error"`
}

type ErrorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// JSON writes v with Kotlin default-omission rules.
func JSON(w http.ResponseWriter, status int, v any) {
	body, err := kjson.Marshal(v)
	if err != nil {
		slog.Error("encode response", "err", err)
		status = http.StatusInternalServerError
		body, _ = kjson.Marshal(ErrorBody{ErrorDetail{"INTERNAL", "Внутренняя ошибка сервера"}})
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

// Error writes the standard error body.
func Error(w http.ResponseWriter, status int, code, message string) {
	JSON(w, status, ErrorBody{ErrorDetail{code, message}})
}

// Internal logs the cause and answers without it: errors can carry SQL, paths and other internals.
func Internal(w http.ResponseWriter, r *http.Request, err error) {
	slog.Error("unhandled error", "method", r.Method, "path", r.URL.Path, "err", err)
	Error(w, http.StatusInternalServerError, "INTERNAL", "Внутренняя ошибка сервера")
}

// Forbidden is the admin-key refusal shared by every admin endpoint.
func Forbidden(w http.ResponseWriter) {
	Error(w, http.StatusForbidden, "FORBIDDEN", "Неверный админ-ключ")
}

// Recover turns a panic into the same opaque 500 as Kotlin's StatusPages.
func Recover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				if err, ok := rec.(error); ok && errors.Is(err, http.ErrAbortHandler) {
					panic(rec)
				}
				slog.Error("panic", "method", r.Method, "path", r.URL.Path, "panic", rec)
				Error(w, http.StatusInternalServerError, "INTERNAL", "Внутренняя ошибка сервера")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// ValidAdminKey compares X-Admin-Key in constant time.
func ValidAdminKey(r *http.Request, key string) bool {
	supplied, ok := r.Header["X-Admin-Key"]
	if !ok || len(supplied) == 0 {
		return false
	}
	s := supplied[0]
	return key != "" && len(s) <= 4096 && subtle.ConstantTimeCompare([]byte(key), []byte(s)) == 1
}

// ClientAddress: the proxy in front appends the real address last; earlier entries are client-supplied.
func ClientAddress(r *http.Request) string {
	addr := ""
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		parts := strings.Split(xff, ",")
		for i := len(parts) - 1; i >= 0; i-- {
			if p := strings.TrimSpace(parts[i]); p != "" {
				addr = p
				break
			}
		}
	}
	if addr == "" {
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			host = r.RemoteAddr
		}
		addr = host
	}
	if len(addr) > 64 {
		addr = addr[:64]
	}
	return addr
}

var ErrTooLarge = errors.New("body too large")

// ReadBody reads at most limit bytes within timeout. ErrTooLarge when the body is bigger.
func ReadBody(r *http.Request, limit int64, timeout time.Duration) ([]byte, error) {
	if r.ContentLength > limit {
		return nil, ErrTooLarge
	}
	type res struct {
		b   []byte
		err error
	}
	ch := make(chan res, 1)
	go func() {
		b, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
		ch <- res{b, err}
	}()
	select {
	case out := <-ch:
		if out.err != nil {
			return nil, out.err
		}
		if int64(len(out.b)) > limit {
			return nil, ErrTooLarge
		}
		return out.b, nil
	case <-time.After(timeout):
		_ = r.Body.Close()
		return nil, errors.New("body read timeout")
	}
}

// Decode reads a JSON body (unknown keys ignored, like the Kotlin server). Missing fields keep
// the values already in v, so callers pre-fill Kotlin defaults before decoding.
func Decode(r *http.Request, limit int64, v any) error {
	b, err := ReadBody(r, limit, 30*time.Second)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// Limiter is a sliding one-hour window per client and for the whole endpoint. In memory on
// purpose: client addresses are hashed, never stored, and are forgotten with the window.
type Limiter struct {
	mu        sync.Mutex
	perClient int
	total     int
	window    time.Duration
	byClient  map[string][]time.Time
	all       []time.Time
	Now       func() time.Time
}

func NewLimiter(perClient, total int) *Limiter {
	return &Limiter{perClient: perClient, total: total, window: time.Hour, byClient: map[string][]time.Time{}, Now: time.Now}
}

func (l *Limiter) TryAcquire(client string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.Now()
	from := now.Add(-l.window)
	l.all = dropOld(l.all, from)
	sum := sha256.Sum256([]byte(client))
	key := hex.EncodeToString(sum[:12])
	mine := dropOld(l.byClient[key], from)
	if len(mine) >= l.perClient || len(l.all) >= l.total {
		l.byClient[key] = mine
		return false
	}
	l.byClient[key] = append(mine, now)
	l.all = append(l.all, now)
	if len(l.byClient) > 10_000 {
		for k, v := range l.byClient {
			if len(v) == 0 || !v[len(v)-1].After(from) {
				delete(l.byClient, k)
			}
		}
	}
	return true
}

func dropOld(q []time.Time, from time.Time) []time.Time {
	i := 0
	for i < len(q) && !q[i].After(from) {
		i++
	}
	return q[i:]
}

// JSONAll writes every field (kotlinx encodeDefaults = true), as the plan editor API did.
func JSONAll(w http.ResponseWriter, status int, v any) {
	body, err := kjson.MarshalAll(v)
	if err != nil {
		slog.Error("encode response", "err", err)
		Error(w, http.StatusInternalServerError, "INTERNAL", "Внутренняя ошибка сервера")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}
