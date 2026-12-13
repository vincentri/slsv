package creds

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type memStore map[string]string

func (m memStore) Get(_ context.Context, name string) (string, bool, error) {
	v, ok := m[name]
	return v, ok, nil
}
func (m memStore) Put(_ context.Context, name, value string) error { m[name] = value; return nil }

type script struct {
	tokens []string
	scope  Scope
	asked  int
}

func (s *script) Token(_ context.Context, p Provider, attempt int) (string, error) {
	s.asked++
	if attempt >= len(s.tokens) {
		return "", errors.New("gave up")
	}
	return s.tokens[attempt], nil
}
func (s *script) Scope(context.Context, Provider) (Scope, error) { return s.scope, nil }

var cf = Provider{Name: "cloudflare", EnvVar: "CLOUDFLARE_API_TOKEN",
	Validate: func(_ context.Context, tok string) error {
		if tok != "good" {
			return errors.New("invalid token")
		}
		return nil
	}}

func TestLookupOrder(t *testing.T) {
	s := memStore{"/slsv/shop/cloudflare-token": "app-wide", "/slsv/shop/prod/cloudflare-token": "stage"}
	r := Resolver{Store: s, App: "shop", Stage: "prod"}
	if v, _ := r.Get(context.Background(), cf); v != "stage" {
		t.Errorf("stage token should beat app-wide, got %q", v)
	}
	r.Stage = "pr-42"
	if v, _ := r.Get(context.Background(), cf); v != "app-wide" {
		t.Errorf("new stages fall back to the app-wide token, got %q", v)
	}
	t.Setenv("CLOUDFLARE_API_TOKEN", "from-env")
	if v, _ := r.Get(context.Background(), cf); v != "from-env" {
		t.Errorf("env wins, got %q", v)
	}
}

func TestMissingTokenIsAskedValidatedAndStored(t *testing.T) {
	s := memStore{}
	ask := &script{tokens: []string{"typo", "good"}, scope: Stage}
	r := Resolver{Store: s, App: "shop", Stage: "prod", Ask: ask}
	v, err := r.Get(context.Background(), cf)
	if err != nil || v != "good" || ask.asked != 2 {
		t.Fatalf("got %q %v after %d asks", v, err, ask.asked)
	}
	if s["/slsv/shop/prod/cloudflare-token"] != "good" || len(s) != 1 {
		t.Errorf("stored %v", s)
	}

	s = memStore{}
	r = Resolver{Store: s, App: "shop", Stage: "prod", Ask: &script{tokens: []string{"good"}, scope: App}}
	r.Get(context.Background(), cf)
	if s["/slsv/shop/cloudflare-token"] != "good" {
		t.Errorf("app-wide scope stored %v", s)
	}
}

func TestNonInteractiveRunsListWhatsMissing(t *testing.T) {
	r := Resolver{Store: memStore{}, App: "shop", Stage: "prod"}
	_, err := r.Get(context.Background(), cf)
	for _, want := range []string{"cloudflare", "CLOUDFLARE_API_TOKEN", "/slsv/shop/prod/cloudflare-token"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error should mention %s: %v", want, err)
		}
	}
}
