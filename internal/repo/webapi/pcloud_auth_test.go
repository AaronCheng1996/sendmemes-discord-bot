package webapi

import (
	"context"
	"errors"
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

// TestReloginWithoutCredentialsIsAnAuthFailure covers the session-token path
// that has nothing to log in with.
func TestReloginWithoutCredentialsIsAnAuthFailure(t *testing.T) {
	t.Parallel()

	c := NewPCloudClient("", "", "", "", "http://127.0.0.1:0", nil)
	if err := c.Login(context.Background()); !errors.Is(err, repo.ErrSourceAuth) {
		t.Fatalf("Login with no credentials = %v, want ErrSourceAuth", err)
	}
}
