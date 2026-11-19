package crypto

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"

	"github.com/go-jose/go-jose/v4"
)

// ParsePrivateJWK parses a JSON-encoded JWK and verifies that it is a valid private key.
func ParsePrivateJWK(rawJWK []byte) (*jose.JSONWebKey, error) {
	var jwk jose.JSONWebKey
	if err := jwk.UnmarshalJSON(rawJWK); err != nil {
		return nil, fmt.Errorf("failed to parse JWK: %w", err)
	}
	if jwk.IsPublic() {
		return nil, errors.New("JWK is a public key, expected a private key")
	}
	if !jwk.Valid() {
		return nil, errors.New("JWK is not valid")
	}
	return &jwk, nil
}

// PrivateJWKToPEM converts a private JWK to a PKCS#8 PEM-encoded private key ("PRIVATE KEY" block).
func PrivateJWKToPEM(jwk *jose.JSONWebKey) ([]byte, error) {
	der, err := x509.MarshalPKCS8PrivateKey(jwk.Key)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal private key to PKCS#8: %w", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), nil
}

// KeyID returns the JWK's "kid" (empty if the JWK has none).
func KeyID(jwk *jose.JSONWebKey) string {
	return jwk.KeyID
}

// PrivateKey holds a PEM-encoded private key and the optional key id and algorithm from the JWK.
type PrivateKey struct {
	// PEM is the PKCS#8 PEM-encoded private key.
	PEM []byte
	// KeyID is the JWK "kid"; empty when the JWK has none.
	KeyID string
	// Algorithm is the JWK "alg"; empty when the JWK has none.
	Algorithm string

	key any
}

var ecdsaCurveByAlgorithm = map[string]elliptic.Curve{
	"ES256": elliptic.P256(),
	"ES384": elliptic.P384(),
	"ES512": elliptic.P521(),
}

// ValidateAlgorithm verifies that the private key can be used to sign with the JWK "alg".
func (p *PrivateKey) ValidateAlgorithm() error {
	switch p.Algorithm {
	case "RS256", "RS384", "RS512":
		if _, ok := p.key.(*rsa.PrivateKey); !ok {
			return fmt.Errorf("signing algorithm %q requires an RSA key, but the JWK contains a key of type %s",
				p.Algorithm, keyTypeName(p.key))
		}
	case "ES256", "ES384", "ES512":
		ecKey, ok := p.key.(*ecdsa.PrivateKey)
		if !ok {
			return fmt.Errorf("signing algorithm %q requires an EC key, but the JWK contains a key of type %s",
				p.Algorithm, keyTypeName(p.key))
		}
		expectedCurve := ecdsaCurveByAlgorithm[p.Algorithm]
		if ecKey.Curve != expectedCurve {
			return fmt.Errorf("signing algorithm %q requires curve %s, but the JWK uses curve %s",
				p.Algorithm, expectedCurve.Params().Name, ecKey.Curve.Params().Name)
		}
	default:
		return fmt.Errorf("unsupported signing algorithm %q", p.Algorithm)
	}
	return nil
}

func keyTypeName(key any) string {
	switch key.(type) {
	case *rsa.PrivateKey:
		return "RSA"
	case *ecdsa.PrivateKey:
		return "EC"
	case ed25519.PrivateKey:
		return "Ed25519"
	default:
		return fmt.Sprintf("%T", key)
	}
}

// ParsePrivateKeyFromJWK parses a raw private JWK into a PrivateKey (PEM + kid + alg).
func ParsePrivateKeyFromJWK(rawJWK []byte) (*PrivateKey, error) {
	jwk, err := ParsePrivateJWK(rawJWK)
	if err != nil {
		return nil, err
	}
	pemKey, err := PrivateJWKToPEM(jwk)
	if err != nil {
		return nil, err
	}
	return &PrivateKey{PEM: pemKey, KeyID: KeyID(jwk), Algorithm: jwk.Algorithm, key: jwk.Key}, nil
}
