package auth

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

const (
	googleIssuer  = "https://accounts.google.com"
	googleJWKSURL = "https://www.googleapis.com/oauth2/v3/certs"
)

// GoogleIdentity is what we accept from a verified Google ID token.
type GoogleIdentity struct {
	Subject       string // "sub": Google's permanent account ID; unlike email it never changes
	Email         string
	EmailVerified bool
	HostedDomain  string // "hd": Google Workspace domain; "ku.th" for KU accounts
	Name          string
}

type GoogleConfig struct {
	ClientID     string
	ClientSecret string
	// RedirectURL must point at the frontend origin (…/api/v1/auth/google/callback),
	// so the callback goes through the Next.js rewrite and cookies stay first-party.
	RedirectURL string
}

// GoogleProvider runs the OAuth 2.0 Authorization Code flow with PKCE against
// Google and verifies the returned OpenID Connect ID token.
type GoogleProvider struct {
	oauth    *oauth2.Config
	verifier *oidc.IDTokenVerifier
}

func NewGoogleProvider(ctx context.Context, cfg GoogleConfig) *GoogleProvider {
	// Google's signing keys are fetched on first use and cached (and refreshed
	// when Google rotates them), so startup needs no network call.
	keys := oidc.NewRemoteKeySet(ctx, googleJWKSURL)
	return &GoogleProvider{
		oauth: &oauth2.Config{
			ClientID:     cfg.ClientID,
			ClientSecret: cfg.ClientSecret,
			RedirectURL:  cfg.RedirectURL,
			Endpoint:     google.Endpoint,
			// Basic identity scopes only: no access to the user's Gmail, Drive, etc.
			Scopes: []string{oidc.ScopeOpenID, "email", "profile"},
		},
		// Checks signature, issuer, audience (our client ID) and expiry.
		verifier: oidc.NewVerifier(googleIssuer, keys, &oidc.Config{ClientID: cfg.ClientID}),
	}
}

// AuthCodeURL is where the browser is sent to sign in with Google.
func (g *GoogleProvider) AuthCodeURL(state, nonce, pkceVerifier string) string {
	return g.oauth.AuthCodeURL(state,
		oauth2.S256ChallengeOption(pkceVerifier),
		oidc.Nonce(nonce),
		// Only a hint for Google's account picker; the real check is on the ID token.
		oauth2.SetAuthURLParam("hd", allowedGoogleDomain),
		// Always show the picker, so people signed in to a personal Gmail can switch to KU.
		oauth2.SetAuthURLParam("prompt", "select_account"),
	)
}

// Exchange trades the one-time code for tokens (server to server, with the
// client secret and the PKCE verifier) and returns the verified identity.
func (g *GoogleProvider) Exchange(ctx context.Context, code, pkceVerifier, nonce string) (GoogleIdentity, error) {
	tok, err := g.oauth.Exchange(ctx, code, oauth2.VerifierOption(pkceVerifier))
	if err != nil {
		return GoogleIdentity{}, fmt.Errorf("google: exchange code: %w", err)
	}
	raw, ok := tok.Extra("id_token").(string)
	if !ok || raw == "" {
		return GoogleIdentity{}, errors.New("google: token response has no id_token")
	}

	idt, err := g.verifier.Verify(ctx, raw)
	if err != nil {
		return GoogleIdentity{}, fmt.Errorf("google: verify id token: %w", err)
	}
	// The nonce ties this ID token to the sign-in we started, so a token
	// captured from another sign-in cannot be replayed here.
	if subtle.ConstantTimeCompare([]byte(idt.Nonce), []byte(nonce)) != 1 {
		return GoogleIdentity{}, errors.New("google: id token nonce mismatch")
	}

	var claims struct {
		Email         string `json:"email"`
		EmailVerified bool   `json:"email_verified"`
		HostedDomain  string `json:"hd"`
		Name          string `json:"name"`
	}
	if err := idt.Claims(&claims); err != nil {
		return GoogleIdentity{}, fmt.Errorf("google: read claims: %w", err)
	}
	return GoogleIdentity{
		Subject:       idt.Subject,
		Email:         claims.Email,
		EmailVerified: claims.EmailVerified,
		HostedDomain:  claims.HostedDomain,
		Name:          claims.Name,
	}, nil
}
