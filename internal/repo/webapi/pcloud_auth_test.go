package webapi

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo"
)

var (
	errTokenRejected     = errors.New("listfolder - API error 2094: Invalid access_token")
	errConnectionDropped = errors.New("listfolder - Decode: unexpected EOF")
)

// TestRetryMarksCredentialRejections checks that a token pCloud keeps refusing
// comes back as repo.ErrSourceAuth, which is what raises the auth alert, while
// a connection that keeps dropping does not.
func TestRetryMarksCredentialRejections(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		callErr  error
		wantAuth bool
	}{
		{"rejected token", errTokenRejected, true},
		{"dropped connection", errConnectionDropped, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := NewPCloudClient("tok", "oauth", "", "", "http://127.0.0.1:0", nil)

			_, err := retryWithRelogin(context.Background(), c, "listfolder", func(context.Context) (int, error) {
				return 0, tt.callErr
			})
			if err == nil {
				t.Fatal("want an error after every attempt failed")
			}

			if got := errors.Is(err, repo.ErrSourceAuth); got != tt.wantAuth {
				t.Fatalf("errors.Is(err, ErrSourceAuth) = %v, want %v (err: %v)", got, tt.wantAuth, err)
			}
		})
	}
}

// TestRetryKeepsATokenItCannotFetchAgain covers a preset token with no
// username behind it. Dropping it on a refusal or a dropped connection used to
// leave the client with no token at all until the bot restarted, so every
// later sync failed even after pCloud recovered.
func TestRetryKeepsATokenItCannotFetchAgain(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		tokenType string
		callErr   error
	}{
		{"oauth, dropped connection", "oauth", errConnectionDropped},
		{"oauth, rejected", "oauth", errTokenRejected},
		{"session, dropped connection", "", errConnectionDropped},
		{"session, rejected", "", errTokenRejected},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := NewPCloudClient("tok", tt.tokenType, "", "", "http://127.0.0.1:0", nil)

			if _, err := retryWithRelogin(context.Background(), c, "listfolder", func(context.Context) (int, error) {
				return 0, tt.callErr
			}); err == nil {
				t.Fatal("want an error after every attempt failed")
			}

			if got := c.authQuery(); !strings.HasSuffix(got, "=tok") {
				t.Fatalf("auth query after the failures = %q, want the preset token kept", got)
			}
		})
	}
}

// TestRetryRecoversFromADroppedConnection checks that an OAuth client rides
// out one EOF with the token it already has.
func TestRetryRecoversFromADroppedConnection(t *testing.T) {
	t.Parallel()

	c := NewPCloudClient("tok", "oauth", "", "", "http://127.0.0.1:0", nil)
	calls := 0

	got, err := retryWithRelogin(context.Background(), c, "listfolder", func(context.Context) (string, error) {
		calls++
		if calls == 1 {
			return "", errConnectionDropped
		}

		return c.authQuery(), nil
	})
	if err != nil {
		t.Fatalf("retry after one EOF = %v, want success", err)
	}

	if got != "access_token=tok" {
		t.Fatalf("second attempt used %q, want access_token=tok", got)
	}
}

// TestReloginWithoutCredentialsIsAnAuthFailure covers the session-token path
// that has nothing to log in with.
func TestReloginWithoutCredentialsIsAnAuthFailure(t *testing.T) {
	t.Parallel()

	c := NewPCloudClient("", "", "", "", "http://127.0.0.1:0", nil)
	if err := c.Login(context.Background()); !errors.Is(err, repo.ErrSourceAuth) {
		t.Fatalf("Login with no credentials = %v, want ErrSourceAuth", err)
	}
}
