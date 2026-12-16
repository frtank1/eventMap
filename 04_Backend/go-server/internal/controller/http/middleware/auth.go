// Package middleware: cross-cutting HTTP concerns (authentication, logging, recovery).
package middleware

import (
	"context"
	"net/http"
	"strings"
)

type ctxKey struct{}

// Verifier turns an access token into a user id.
type Verifier interface {
	UserID(token string) (string, error)
}

// UserID is the authenticated user of the request, or "".
func UserID(r *http.Request) string {
	v, _ := r.Context().Value(ctxKey{}).(string)
	return v
}

func bearer(r *http.Request) (string, bool) {
	h := r.Header.Get("Authorization")
	if h == "" {
		return "", false
	}
	scheme, token, ok := strings.Cut(h, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return "", true
	}
	return strings.TrimSpace(token), true
}

func challenge(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", `Bearer realm="eventmap"`)
	w.WriteHeader(http.StatusUnauthorized)
}

// Auth requires a valid access token, as Ktor's authenticate("auth-jwt"): otherwise 401, empty body.
func Auth(v Verifier) func(http.Handler) http.Handler {
	return auth(v, false)
}

// OptionalAuth lets requests without credentials through; invalid credentials still get 401.
func OptionalAuth(v Verifier) func(http.Handler) http.Handler {
	return auth(v, true)
}

func auth(v Verifier, optional bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			token, present := bearer(r)
			if !present {
				if optional {
					next.ServeHTTP(w, r)
					return
				}
				challenge(w)
				return
			}
			uid, err := v.UserID(token)
			if err != nil || token == "" {
				challenge(w)
				return
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, uid)))
		})
	}
}
