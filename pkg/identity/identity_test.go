package identity_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/gucooing/gateapi/pkg/identity"
)

func TestCredentials(t *testing.T) {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_, receiverKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sender, err := identity.New(identity.Config{Service: "proxy.gateapi.internal", SigningKey: private, TTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	keys := map[string]ed25519.PublicKey{"proxy.gateapi.internal": append(ed25519.PublicKey(nil), public...)}
	receiver, err := identity.New(identity.Config{Service: "account.gateapi.internal", SigningKey: receiverKey, TTL: time.Minute, VerificationKeys: keys})
	if err != nil {
		t.Fatal(err)
	}
	// Caller-owned config must not mutate a live verifier.
	keys["proxy.gateapi.internal"][0] ^= 0xff
	delete(keys, "proxy.gateapi.internal")
	subject := identity.Subject{SubjectType: identity.TypeUser, ID: "user-1", SessionID: "session-1", KeyID: "key-1", RequestID: "request-1"}
	raw, err := sender.Issue(subject, "account.gateapi.internal")
	if err != nil {
		t.Fatal(err)
	}
	got, err := receiver.Verify(raw, sender.Service())
	if err != nil || got != subject {
		t.Fatalf("verify = %+v, %v", got, err)
	}
	if _, err := receiver.Verify(raw, "admin.gateapi.internal"); !errors.Is(err, identity.ErrInvalidCredential) {
		t.Fatalf("wrong peer: %v", err)
	}

	cases := []struct {
		name   string
		change func(jwt.MapClaims)
	}{
		{"expired", func(c jwt.MapClaims) {
			c["iat"] = time.Now().Add(-2 * time.Minute).Unix()
			c["nbf"] = c["iat"]
			c["exp"] = time.Now().Add(-time.Minute).Unix()
		}},
		{"wrong_audience", func(c jwt.MapClaims) { c["aud"] = []string{"billing.gateapi.internal"} }},
		{"multiple_audiences", func(c jwt.MapClaims) { c["aud"] = []string{"account.gateapi.internal", "billing.gateapi.internal"} }},
		{"forged_issuer", func(c jwt.MapClaims) { c["iss"] = "admin.gateapi.internal" }},
		{"missing_expiry", func(c jwt.MapClaims) { delete(c, "exp") }},
		{"missing_issued_at", func(c jwt.MapClaims) { delete(c, "iat") }},
		{"excessive_lifetime", func(c jwt.MapClaims) { c["exp"] = time.Now().Add(time.Hour).Unix() }},
		{"unknown_subject_type", func(c jwt.MapClaims) { actor := subject; actor.SubjectType = "root"; c["actor"] = actor }},
		{"control_character", func(c jwt.MapClaims) { actor := subject; actor.SessionID = "bad\tvalue"; c["actor"] = actor }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Now().Unix()
			claims := jwt.MapClaims{"iss": sender.Service(), "sub": subject.ID, "aud": []string{receiver.Service()}, "iat": now, "nbf": now, "exp": now + 60, "actor": subject}
			tc.change(claims)
			token := jwt.NewWithClaims(jwt.SigningMethodEdDSA, claims)
			token.Header["typ"] = "gateapi-internal+jwt"
			raw, err := token.SignedString(private)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := receiver.Verify(raw, sender.Service()); !errors.Is(err, identity.ErrInvalidCredential) {
				t.Fatalf("accepted invalid credential: %v", err)
			}
		})
	}
	subject.SubjectType = "unknown"
	if _, err := sender.Issue(subject, receiver.Service()); err == nil {
		t.Fatal("signed an unknown subject type")
	}
	if _, err := identity.New(identity.Config{Service: sender.Service(), SigningKey: private[:32], TTL: time.Minute}); err == nil {
		t.Fatal("accepted invalid private key size")
	}
}

func TestHTTPBoundaryAndContextValues(t *testing.T) {
	original := identity.Subject{SubjectType: identity.TypeUser, ID: "1", RequestID: "trusted-old"}
	parent, cancel := context.WithCancel(context.Background())
	defer cancel()
	ctx := identity.WithSubject(parent, original)
	original.ID = "mutated"
	got, ok := identity.FromContext(ctx)
	if !ok || got.ID != "1" {
		t.Fatal("context aliases input")
	}
	got.ID = "mutated-again"
	got, _ = identity.FromContext(ctx)
	if got.ID != "1" {
		t.Fatal("context aliases output")
	}
	req := httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx)
	req.Header.Set("Authorization", "Bearer external-token")
	req.Header["x-internal-user"] = []string{"forged"} // intentionally noncanonical casing
	req.Header.Set(identity.CredentialHeader, "forged")
	req.Header.Set(identity.RequestIDHeader, "attacker-request")
	recorder := httptest.NewRecorder()
	identity.HTTPBoundary(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := identity.FromContext(r.Context()); ok {
			t.Fatal("boundary retained a previous subject")
		}
		if r.Header.Get("Authorization") != "Bearer external-token" {
			t.Fatal("external authenticator lost its token")
		}
		if len(r.Header["x-internal-user"]) != 0 || r.Header.Get(identity.CredentialHeader) != "" {
			t.Fatal("identity header survived boundary")
		}
		id := identity.RequestID(r.Context())
		if len(id) != 32 || id == "attacker-request" || w.Header().Get(identity.RequestIDHeader) != id {
			t.Fatal("request ID not generated")
		}
		cancel()
		if r.Context().Err() != context.Canceled {
			t.Fatal("boundary lost cancellation")
		}
	})).ServeHTTP(recorder, req)
	if req.Header.Get(identity.CredentialHeader) != "forged" {
		t.Fatal("boundary mutated input request")
	}
}

func TestKeyFiles(t *testing.T) {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	privateDER, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	publicDER, err := x509.MarshalPKIXPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	privatePath, publicPath := filepath.Join(dir, "private.pem"), filepath.Join(dir, "public.pem")
	if err := os.WriteFile(privatePath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privateDER}), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(publicPath, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: publicDER}), 0600); err != nil {
		t.Fatal(err)
	}
	gotPrivate, err := identity.LoadSigningKey(privatePath)
	if err != nil || !private.Equal(gotPrivate) {
		t.Fatalf("private key: %v", err)
	}
	gotPublic, err := identity.LoadVerificationKey(publicPath)
	if err != nil || !public.Equal(gotPublic) {
		t.Fatalf("public key: %v", err)
	}
	loaded, err := identity.LoadCredentials(identity.FileConfig{Service: "account.gateapi.internal", SigningKeyFile: privatePath, VerificationKeyFiles: map[string]string{"account.gateapi.internal": publicPath}, TTL: time.Minute})
	if err != nil || loaded.Service() != "account.gateapi.internal" {
		t.Fatalf("load credentials: %v", err)
	}
	if _, err := identity.LoadSigningKey(publicPath); err == nil {
		t.Fatal("accepted PUBLIC KEY as private")
	}
	if err := os.WriteFile(publicPath, []byte("not a PEM key"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := identity.LoadVerificationKey(publicPath); err == nil {
		t.Fatal("accepted invalid PEM")
	}
}
