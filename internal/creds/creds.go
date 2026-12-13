// Package creds finds the API tokens a cloud stage needs for providers other than AWS
// (ADR 0007): environment variable, then the stage's token, then the app-wide token, both
// SSM SecureStrings in the stage's AWS account. A missing token is asked for when a person
// is at the terminal, and fails with what to set when not (CI).
//
// ponytail: API tokens only. Personal OAuth logins in the OS keychain (ADR 0007) need an
// OAuth app registered with each provider; add them between env and stage token then.
package creds

import (
	"context"
	"fmt"
	"os"
)

// Provider describes one provider's token.
type Provider struct {
	Name     string
	EnvVar   string
	TokenURL string                                        // where to create a token
	Validate func(ctx context.Context, token string) error // rejects tokens that don't work
}

// Store holds tokens: SSM Parameter Store in production.
type Store interface {
	Get(ctx context.Context, name string) (value string, found bool, err error)
	Put(ctx context.Context, name, value string) error
}

// Scope is where an entered token is saved.
type Scope int

const (
	Stage Scope = iota // this stage only
	App                // every stage of the app without its own token
)

// Asker talks to the person at the terminal. Token's attempt counts from 0, so it can say
// why it's asking again. Both return ctx's error when ctx ends (Ctrl-C) while waiting.
type Asker interface {
	Token(ctx context.Context, p Provider, attempt int) (string, error)
	Scope(ctx context.Context, p Provider) (Scope, error)
}

// Resolver finds tokens for one app and stage. Ask is nil when nobody can answer (CI).
type Resolver struct {
	Store      Store
	App, Stage string
	Ask        Asker
}

func (r Resolver) stageKey(p Provider) string {
	return fmt.Sprintf("/slsv/%s/%s/%s-token", r.App, r.Stage, p.Name)
}
func (r Resolver) appKey(p Provider) string { return fmt.Sprintf("/slsv/%s/%s-token", r.App, p.Name) }

// Get returns p's token, asking for one and saving it if none is found.
func (r Resolver) Get(ctx context.Context, p Provider) (string, error) {
	if v := os.Getenv(p.EnvVar); v != "" {
		return v, nil
	}
	for _, key := range []string{r.stageKey(p), r.appKey(p)} {
		v, found, err := r.Store.Get(ctx, key)
		if err != nil {
			return "", fmt.Errorf("%s token at %s: %w", p.Name, key, err)
		}
		if found {
			return v, nil
		}
	}
	if r.Ask == nil {
		return "", fmt.Errorf("no %s token: set %s, or run slsv in a terminal once to save one to %s (or %s for every stage)",
			p.Name, p.EnvVar, r.stageKey(p), r.appKey(p))
	}
	const attempts = 3
	for attempt := range attempts {
		tok, err := r.Ask.Token(ctx, p, attempt)
		if err != nil {
			return "", err
		}
		if err := p.Validate(ctx, tok); err != nil {
			if attempt == attempts-1 {
				return "", fmt.Errorf("%s token: %w", p.Name, err)
			}
			continue
		}
		scope, err := r.Ask.Scope(ctx, p)
		if err != nil {
			return "", err
		}
		key := r.stageKey(p)
		if scope == App {
			key = r.appKey(p)
		}
		if err := r.Store.Put(ctx, key, tok); err != nil {
			return "", fmt.Errorf("saving %s token to %s: %w", p.Name, key, err)
		}
		return tok, nil
	}
	panic("unreachable")
}
