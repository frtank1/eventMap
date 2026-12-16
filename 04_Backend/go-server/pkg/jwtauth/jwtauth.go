// Package jwtauth issues and checks the tokens the Kotlin server used (java-jwt, HS256):
// access tokens carry issuer, audience, userId and a 15-minute expiry; refresh tokens carry
// issuer, userId, type=refresh, a jti and a 30-day expiry, and have no audience.
package jwtauth

import (
	"errors"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

const (
	AccessTTL  = 15 * time.Minute
	RefreshTTL = 30 * 24 * time.Hour
)

type Service struct {
	secret   []byte
	issuer   string
	audience string
	Now      func() time.Time
}

func New(secret, issuer, audience string) *Service {
	return &Service{secret: []byte(secret), issuer: issuer, audience: audience, Now: time.Now}
}

func (s *Service) sign(claims jwt.MapClaims) (string, error) {
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(s.secret)
}

func (s *Service) Access(userID string) (string, error) {
	return s.sign(jwt.MapClaims{"iss": s.issuer, "aud": s.audience, "userId": userID,
		"exp": s.Now().Add(AccessTTL).Unix()})
}

func (s *Service) Refresh(userID string) (string, error) {
	return s.sign(jwt.MapClaims{"iss": s.issuer, "userId": userID, "type": "refresh",
		"jti": uuid.NewString(), "exp": s.Now().Add(RefreshTTL).Unix()})
}

// UserID verifies an access token and returns its userId.
func (s *Service) UserID(token string) (string, error) {
	t, err := jwt.Parse(token, func(*jwt.Token) (any, error) { return s.secret, nil },
		jwt.WithValidMethods([]string{"HS256"}), jwt.WithIssuer(s.issuer), jwt.WithAudience(s.audience),
		jwt.WithTimeFunc(s.Now))
	if err != nil {
		return "", err
	}
	claims, _ := t.Claims.(jwt.MapClaims)
	uid, ok := claims["userId"].(string)
	if !ok {
		return "", errors.New("no userId")
	}
	return uid, nil
}
