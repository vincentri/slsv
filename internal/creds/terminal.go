package creds

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"
)

// Terminal asks on stdin/stderr, hiding the token as it's typed. It returns nil when stdin
// isn't a terminal, so callers fall back to the non-interactive error.
func Terminal() Asker {
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return nil
	}
	return terminal{in: bufio.NewReader(os.Stdin), out: os.Stderr}
}

type terminal struct {
	in  *bufio.Reader
	out io.Writer
}

func (t terminal) Token(ctx context.Context, p Provider, attempt int) (string, error) {
	if attempt == 0 {
		fmt.Fprintf(t.out, "\nslsv needs a %s API token (or set %s).\nCreate one at %s\n", p.Name, p.EnvVar, p.TokenURL)
	} else {
		fmt.Fprintln(t.out, "That token didn't work, try again.")
	}
	fmt.Fprintf(t.out, "%s token: ", p.Name)
	fd := int(os.Stdin.Fd())
	state, err := term.GetState(fd)
	if err != nil {
		return "", err
	}
	tok, err := read(ctx, func() (string, error) { b, err := term.ReadPassword(fd); return string(b), err })
	if ctx.Err() != nil {
		term.Restore(fd, state) // ReadPassword turned echo off and is still waiting
	}
	fmt.Fprintln(t.out)
	return strings.TrimSpace(tok), err
}

func (t terminal) Scope(ctx context.Context, p Provider) (Scope, error) {
	fmt.Fprintf(t.out, "Save it for [a]ll stages of this app, or just [t]his stage? [a] ")
	line, err := read(ctx, func() (string, error) { return t.in.ReadString('\n') })
	if err != nil && err != io.EOF {
		return Stage, err
	}
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(line)), "t") {
		return Stage, nil
	}
	return App, nil
}

// read runs a blocking terminal read, giving up when ctx ends. The abandoned read stays
// blocked on stdin, which is fine: slsv is exiting.
func read(ctx context.Context, f func() (string, error)) (string, error) {
	type result struct {
		s   string
		err error
	}
	done := make(chan result, 1)
	go func() { s, err := f(); done <- result{s, err} }()
	select {
	case r := <-done:
		return r.s, r.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}
