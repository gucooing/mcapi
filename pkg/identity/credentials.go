package identity

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const MaxCredentialTTL = 5 * time.Minute
const CredentialHeader = "x-gateapi-identity"

var ErrInvalidCredential = errors.New("identity: invalid internal credential")

// Config uses independent Ed25519 keys per issuing service. Generate keys with
// ed25519.GenerateKey; load them from deployment secrets, not source control.
// VerificationKeys explicitly defines trusted issuers; an empty map trusts none.
type Config struct {
	Service          string
	SigningKey       ed25519.PrivateKey
	VerificationKeys map[string]ed25519.PublicKey
	TTL              time.Duration
}

type Credentials struct {
	service          string
	signingKey       ed25519.PrivateKey
	verificationKeys map[string]ed25519.PublicKey
	ttl              time.Duration
}

type credentialClaims struct {
	jwt.RegisteredClaims
	Actor Subject `json:"actor"`
}

func New(cfg Config) (*Credentials, error) {
	if err := ValidateServiceDNS(cfg.Service); err != nil {
		return nil, err
	}
	if cfg.TTL < time.Second || cfg.TTL > MaxCredentialTTL {
		return nil, fmt.Errorf("identity: TTL must be between one second and %s", MaxCredentialTTL)
	}
	if len(cfg.SigningKey) != ed25519.PrivateKeySize {
		return nil, errors.New("identity: signing key must be a 64-byte Ed25519 private key")
	}
	seed := cfg.SigningKey.Seed()
	if bytes.Equal(seed, make([]byte, ed25519.SeedSize)) || !bytes.Equal(cfg.SigningKey, ed25519.NewKeyFromSeed(seed)) {
		return nil, errors.New("identity: invalid Ed25519 private key")
	}
	keys := make(map[string]ed25519.PublicKey, len(cfg.VerificationKeys))
	for issuer, key := range cfg.VerificationKeys {
		if err := ValidateServiceDNS(issuer); err != nil {
			return nil, err
		}
		if len(key) != ed25519.PublicKeySize || bytes.Equal(key, make([]byte, ed25519.PublicKeySize)) {
			return nil, errors.New("identity: verification key must be a nonzero 32-byte Ed25519 public key")
		}
		keys[issuer] = bytes.Clone(key)
	}
	return &Credentials{service: cfg.Service, signingKey: bytes.Clone(cfg.SigningKey), verificationKeys: keys, ttl: cfg.TTL}, nil
}

func (c *Credentials) Service() string { return c.service }

// Issue signs a fresh internal credential for exactly one target service.
func (c *Credentials) Issue(subject Subject, audience string) (string, error) {
	if err := ValidateServiceDNS(audience); err != nil {
		return "", err
	}
	if err := validateSubject(subject); err != nil {
		return "", err
	}
	if subject.SubjectType == TypeService && subject.ID != c.service {
		return "", ErrInvalidCredential
	}
	now := time.Now().UTC().Truncate(time.Second)
	claims := credentialClaims{
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer: c.service, Subject: subject.ID, Audience: jwt.ClaimStrings{audience},
			IssuedAt: jwt.NewNumericDate(now), NotBefore: jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(c.ttl)),
		},
		Actor: subject,
	}
	token := jwt.NewWithClaims(jwt.SigningMethodEdDSA, claims)
	token.Header["typ"] = "gateapi-internal+jwt"
	return token.SignedString(c.signingKey)
}

// Verify must receive a service identity obtained from a verified mTLS peer,
// never from request metadata. The receiver service is the required audience.
func (c *Credentials) Verify(raw, verifiedService string) (Subject, error) {
	key, ok := c.verificationKeys[verifiedService]
	if !ok || len(raw) == 0 || len(raw) > 8192 {
		return Subject{}, ErrInvalidCredential
	}
	claims := new(credentialClaims)
	token, err := jwt.ParseWithClaims(raw, claims, func(token *jwt.Token) (any, error) {
		if token.Header["typ"] != "gateapi-internal+jwt" {
			return nil, ErrInvalidCredential
		}
		return key, nil
	}, jwt.WithValidMethods([]string{jwt.SigningMethodEdDSA.Alg()}),
		jwt.WithIssuer(verifiedService), jwt.WithAudience(c.service),
		jwt.WithExpirationRequired(), jwt.WithNotBeforeRequired(), jwt.WithIssuedAt(), jwt.WithStrictDecoding())
	if err != nil || !token.Valid {
		return Subject{}, ErrInvalidCredential
	}
	if claims.IssuedAt == nil || claims.ExpiresAt == nil || claims.NotBefore == nil ||
		len(claims.Audience) != 1 || claims.Subject != claims.Actor.ID ||
		!claims.NotBefore.Equal(claims.IssuedAt.Time) ||
		!claims.ExpiresAt.After(claims.IssuedAt.Time) ||
		claims.ExpiresAt.Sub(claims.IssuedAt.Time) > MaxCredentialTTL {
		return Subject{}, ErrInvalidCredential
	}
	if validateSubject(claims.Actor) != nil || (claims.Actor.SubjectType == TypeService && claims.Actor.ID != verifiedService) {
		return Subject{}, ErrInvalidCredential
	}
	return claims.Actor, nil
}
