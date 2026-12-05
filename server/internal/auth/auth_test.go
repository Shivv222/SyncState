package auth

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

type fixture struct {
	key *rsa.PrivateKey
	c   *Cognito
	now time.Time
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	jwks := map[string]any{"keys": []map[string]string{{
		"kid": "k1", "kty": "RSA", "alg": "RS256", "use": "sig",
		"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
		"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
	}}}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _ = json.NewEncoder(w).Encode(jwks) }))
	t.Cleanup(ts.Close)
	f := &fixture{key: key, now: time.Unix(1_800_000_000, 0)}
	f.c = &Cognito{Region: "eu-west-1", UserPoolID: "eu-west-1_TEST", ClientID: "client123", JWKSURL: ts.URL, Now: func() time.Time { return f.now }}
	return f
}

func (f *fixture) sign(t *testing.T, kid string, cl map[string]any) string {
	t.Helper()
	enc := func(v any) string { b, _ := json.Marshal(v); return base64.RawURLEncoding.EncodeToString(b) }
	head := enc(map[string]string{"alg": "RS256", "kid": kid, "typ": "JWT"})
	body := enc(cl)
	sum := sha256.Sum256([]byte(head + "." + body))
	sig, err := rsa.SignPKCS1v15(rand.Reader, f.key, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	return head + "." + body + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func (f *fixture) claims() map[string]any {
	return map[string]any{
		"sub": "6f1c2b9e-1111-2222-3333-444455556666", "iss": f.c.issuer(), "aud": "client123",
		"token_use": "id", "exp": f.now.Add(time.Hour).Unix(),
	}
}

func TestCognitoAcceptsValidIDToken(t *testing.T) {
	f := newFixture(t)
	sub, err := f.c.Verify(context.Background(), f.sign(t, "k1", f.claims()))
	if err != nil || sub != "6f1c2b9e-1111-2222-3333-444455556666" {
		t.Fatalf("sub=%q err=%v", sub, err)
	}
}

func TestCognitoRejectsBadTokens(t *testing.T) {
	f := newFixture(t)
	cases := map[string]func(map[string]any){
		"expired":      func(c map[string]any) { c["exp"] = f.now.Add(-time.Hour).Unix() },
		"wrong client": func(c map[string]any) { c["aud"] = "someone-else" },
		"wrong issuer": func(c map[string]any) { c["iss"] = "https://evil.example" },
		"access token": func(c map[string]any) { c["token_use"] = "access" },
		"odd user id":  func(c map[string]any) { c["sub"] = "a b" },
	}
	for name, mutate := range cases {
		cl := f.claims()
		mutate(cl)
		if _, err := f.c.Verify(context.Background(), f.sign(t, "k1", cl)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}

	good := f.sign(t, "k1", f.claims())
	tampered := good[:len(good)-4] + "AAAA"
	if _, err := f.c.Verify(context.Background(), tampered); !errors.Is(err, ErrBadToken) {
		t.Errorf("tampered signature: %v", err)
	}
	if _, err := f.c.Verify(context.Background(), f.sign(t, "unknown-kid", f.claims())); err == nil {
		t.Error("unknown key accepted")
	}
	if _, err := f.c.Verify(context.Background(), "not.a.jwt"); err == nil {
		t.Error("garbage accepted")
	}
}

func TestCognitoReadsBearerHeader(t *testing.T) {
	f := newFixture(t)
	r := httptest.NewRequest("GET", "/api/state?user=someone-else", nil)
	if _, err := f.c.FromRequest(r); !errors.Is(err, ErrNoToken) {
		t.Fatalf("no header: %v", err)
	}
	r.Header.Set("Authorization", "Bearer "+f.sign(t, "k1", f.claims()))
	sub, err := f.c.FromRequest(r)
	if err != nil || sub == "someone-else" {
		t.Fatalf("sub=%q err=%v (?user= must be ignored)", sub, err)
	}
}

func TestDemoUsesQueryUser(t *testing.T) {
	r := httptest.NewRequest("GET", "/api/state?user=u_abc", nil)
	if u, err := (Demo{}).FromRequest(r); err != nil || u != "u_abc" {
		t.Fatalf("u=%q err=%v", u, err)
	}
	r = httptest.NewRequest("GET", "/api/state?user=bad%20id", nil)
	if _, err := (Demo{}).FromRequest(r); err == nil {
		t.Fatal("bad id accepted")
	}
}
