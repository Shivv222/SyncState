// Package auth decides who is calling.
//
// Two modes:
//   - demo: the user id comes from ?user= (every browser gets a private,
//     random session). No sign-in. Good for local runs and public demos.
//   - cognito: the caller sends an Amazon Cognito ID token; the user id is
//     its verified `sub` claim. ?user= is ignored.
package auth

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
)

var (
	ErrNoToken  = errors.New("sign-in required")
	ErrBadToken = errors.New("invalid or expired sign-in")
	ErrBadUser  = errors.New("bad user id")
)

var idRe = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,64}$`)

// Authenticator turns a request (or a token sent over the WebSocket) into a user id.
type Authenticator interface {
	// FromRequest reads the Authorization header (or ?user= in demo mode).
	FromRequest(r *http.Request) (string, error)
	// FromToken checks a bare token, as sent in the WebSocket hello.
	// In demo mode the "token" is ignored and r's ?user= is used.
	FromToken(ctx context.Context, r *http.Request, token string) (string, error)
	// PublicConfig is what the browser needs to sign in (served at /api/config).
	PublicConfig() map[string]any
}

// ---- demo ------------------------------------------------------------------

type Demo struct{}

func (Demo) FromRequest(r *http.Request) (string, error) {
	u := r.URL.Query().Get("user")
	if u == "" {
		u = "u_42"
	}
	if !idRe.MatchString(u) {
		return "", ErrBadUser
	}
	return u, nil
}

func (d Demo) FromToken(_ context.Context, r *http.Request, _ string) (string, error) {
	return d.FromRequest(r)
}

func (Demo) PublicConfig() map[string]any { return map[string]any{"auth": "demo"} }

// ---- cognito ---------------------------------------------------------------

// Cognito verifies RS256 ID tokens issued by one user pool for one app client.
type Cognito struct {
	Region     string
	UserPoolID string
	ClientID   string
	// Domain is the hosted sign-in page, e.g. statesync-ab12.auth.eu-west-1.amazoncognito.com.
	Domain string

	// JWKSURL overrides the key URL (tests). Defaults to the pool's well-known URL.
	JWKSURL string
	// Issuer overrides the expected issuer (tests).
	Issuer string
	Client *http.Client
	Now    func() time.Time

	mu        sync.Mutex
	keys      map[string]*rsa.PublicKey
	fetchedAt time.Time
}

func (c *Cognito) issuer() string {
	if c.Issuer != "" {
		return c.Issuer
	}
	return fmt.Sprintf("https://cognito-idp.%s.amazonaws.com/%s", c.Region, c.UserPoolID)
}

func (c *Cognito) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *Cognito) PublicConfig() map[string]any {
	return map[string]any{"auth": "cognito", "region": c.Region, "clientId": c.ClientID, "domain": c.Domain}
}

func (c *Cognito) FromRequest(r *http.Request) (string, error) {
	h := r.Header.Get("Authorization")
	tok, ok := strings.CutPrefix(h, "Bearer ")
	if !ok || tok == "" {
		return "", ErrNoToken
	}
	return c.Verify(r.Context(), tok)
}

func (c *Cognito) FromToken(ctx context.Context, _ *http.Request, token string) (string, error) {
	if token == "" {
		return "", ErrNoToken
	}
	return c.Verify(ctx, token)
}

type header struct {
	Alg string `json:"alg"`
	Kid string `json:"kid"`
}

type claims struct {
	Sub      string `json:"sub"`
	Iss      string `json:"iss"`
	Aud      string `json:"aud"`
	TokenUse string `json:"token_use"`
	Exp      int64  `json:"exp"`
}

// Verify checks signature, issuer, audience, token use and expiry, and returns `sub`.
func (c *Cognito) Verify(ctx context.Context, token string) (string, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return "", ErrBadToken
	}
	var h header
	if err := decodePart(parts[0], &h); err != nil || h.Alg != "RS256" || h.Kid == "" {
		return "", ErrBadToken
	}
	key, err := c.key(ctx, h.Kid)
	if err != nil {
		return "", err
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return "", ErrBadToken
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if rsa.VerifyPKCS1v15(key, crypto.SHA256, sum[:], sig) != nil {
		return "", ErrBadToken
	}
	var cl claims
	if err := decodePart(parts[1], &cl); err != nil {
		return "", ErrBadToken
	}
	const leeway = 30 // seconds of clock skew allowed
	switch {
	case cl.Iss != c.issuer(), cl.Aud != c.ClientID, cl.TokenUse != "id":
		return "", ErrBadToken
	case c.now().Unix() > cl.Exp+leeway:
		return "", ErrBadToken
	case !idRe.MatchString(cl.Sub):
		return "", ErrBadUser
	}
	return cl.Sub, nil
}

func decodePart(s string, v any) error {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// key returns the signing key for kid, refreshing the key set when an
// unknown kid shows up (Cognito rotates keys), at most once a minute.
func (c *Cognito) key(ctx context.Context, kid string) (*rsa.PublicKey, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if k, ok := c.keys[kid]; ok {
		return k, nil
	}
	if c.keys != nil && c.now().Sub(c.fetchedAt) < time.Minute {
		return nil, ErrBadToken
	}
	keys, err := c.fetch(ctx)
	if err != nil {
		return nil, fmt.Errorf("fetch signing keys: %w", err)
	}
	c.keys, c.fetchedAt = keys, c.now()
	if k, ok := keys[kid]; ok {
		return k, nil
	}
	return nil, ErrBadToken
}

func (c *Cognito) fetch(ctx context.Context) (map[string]*rsa.PublicKey, error) {
	url := c.JWKSURL
	if url == "" {
		url = c.issuer() + "/.well-known/jwks.json"
	}
	client := c.Client
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("jwks: %s", res.Status)
	}
	var set struct {
		Keys []struct {
			Kid string `json:"kid"`
			Kty string `json:"kty"`
			N   string `json:"n"`
			E   string `json:"e"`
		} `json:"keys"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&set); err != nil {
		return nil, err
	}
	out := map[string]*rsa.PublicKey{}
	for _, k := range set.Keys {
		if k.Kty != "RSA" {
			continue
		}
		n, err1 := base64.RawURLEncoding.DecodeString(k.N)
		e, err2 := base64.RawURLEncoding.DecodeString(k.E)
		if err1 != nil || err2 != nil || len(e) > 4 {
			continue
		}
		out[k.Kid] = &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
	}
	return out, nil
}
