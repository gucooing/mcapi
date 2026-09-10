package identity

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

// LoadSigningKey reads one unencrypted PKCS#8 PRIVATE KEY PEM block containing
// an Ed25519 private key. Applications pass the result to Config.SigningKey.
func LoadSigningKey(path string) (ed25519.PrivateKey, error) {
	block, err := loadKeyPEM(path, "PRIVATE KEY")
	if err != nil {
		return nil, err
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("identity: parse PKCS#8 private key: %w", err)
	}
	signingKey, ok := key.(ed25519.PrivateKey)
	if !ok || len(signingKey) != ed25519.PrivateKeySize {
		return nil, errors.New("identity: signing key must use Ed25519")
	}
	return signingKey, nil
}

// LoadVerificationKey reads one PKIX PUBLIC KEY PEM block containing an Ed25519
// public key. Applications map the result to its issuer DNS in VerificationKeys.
func LoadVerificationKey(path string) (ed25519.PublicKey, error) {
	block, err := loadKeyPEM(path, "PUBLIC KEY")
	if err != nil {
		return nil, err
	}
	key, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("identity: parse PKIX public key: %w", err)
	}
	publicKey, ok := key.(ed25519.PublicKey)
	if !ok || len(publicKey) != ed25519.PublicKeySize {
		return nil, errors.New("identity: verification key must use Ed25519")
	}
	return publicKey, nil
}

func loadKeyPEM(path, kind string) (*pem.Block, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("identity: read key file: %w", err)
	}
	// pem.Decode skips leading text; reject it to keep the accepted format exact.
	text := strings.TrimSpace(string(raw))
	if !strings.HasPrefix(text, "-----BEGIN "+kind+"-----") {
		return nil, fmt.Errorf("identity: expected %s PEM", kind)
	}
	block, rest := pem.Decode([]byte(text))
	if block == nil || block.Type != kind || len(block.Headers) != 0 || strings.TrimSpace(string(rest)) != "" {
		return nil, fmt.Errorf("identity: expected exactly one unencrypted %s PEM block", kind)
	}
	return block, nil
}

// FileConfig is the deployment form of Config. Keys use unencrypted PKCS#8
// private PEM and PKIX public PEM files; all issuers are explicit service DNSes.
type FileConfig struct {
	Service              string
	SigningKeyFile       string
	VerificationKeyFiles map[string]string
	TTL                  time.Duration
}

func LoadCredentials(cfg FileConfig) (*Credentials, error) {
	key, err := LoadSigningKey(cfg.SigningKeyFile)
	if err != nil {
		return nil, err
	}
	keys := make(map[string]ed25519.PublicKey, len(cfg.VerificationKeyFiles))
	for issuer, filename := range cfg.VerificationKeyFiles {
		public, err := LoadVerificationKey(filename)
		if err != nil {
			return nil, fmt.Errorf("identity: verification key for %q: %w", issuer, err)
		}
		keys[issuer] = public
	}
	return New(Config{Service: cfg.Service, SigningKey: key, VerificationKeys: keys, TTL: cfg.TTL})
}
