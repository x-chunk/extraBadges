package auth

import (
	"context"
	"errors"
	"regexp"
	"testing"
	"time"

	"go.mauve.xchunk.org/orbit/internal/db"
)

type fixture struct {
	*Tokens
	t   *testing.T
	now time.Time
}

func newTokens(t *testing.T) *fixture {
	t.Helper()
	d, err := db.Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	f := &fixture{t: t, now: time.Unix(1_700_000_000, 5000)}
	f.Tokens, err = NewTokens(context.Background(), d, time.Hour, func() time.Time { return f.now })
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *fixture) issue(userID int64, old string) string {
	f.t.Helper()
	token, _, err := f.Issue(context.Background(), userID, old)
	if err != nil {
		f.t.Fatal(err)
	}
	return token
}

// want checks which user a token stands for; 0 means it must be dead.
func (f *fixture) want(token string, userID int64) {
	f.t.Helper()
	got, err := f.UserID(context.Background(), token)
	if got != userID || (userID == 0) != errors.Is(err, ErrInvalidToken) {
		f.t.Fatalf("UserID = %d, %v; want %d", got, err, userID)
	}
}

func TestTokenLifetime(t *testing.T) {
	f := newTokens(t)
	token, expires, err := f.Issue(context.Background(), 1, "")
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^orb_[A-Za-z0-9_-]{43}$`).MatchString(token) {
		t.Fatalf("token = %q", token)
	}
	if !expires.Equal(time.Unix(1_700_003_600, 0)) {
		t.Fatalf("expires = %v", expires)
	}
	f.want(token, 1)
	f.want("", 0)
	f.want("orb_unknown", 0)
	f.now = expires
	f.want(token, 0)
}

func TestTokenIsStoredHashed(t *testing.T) {
	f := newTokens(t)
	token := f.issue(1, "")
	var n int
	if err := f.db.QueryRow(`SELECT count(*) FROM tokens WHERE instr(hash, ?) > 0`, token).Scan(&n); err != nil || n != 0 {
		t.Fatalf("raw token found in %d rows, %v", n, err)
	}
}

func TestRenew(t *testing.T) {
	f := newTokens(t)
	mine, theirs := f.issue(1, ""), f.issue(2, "")
	renewed := f.issue(1, mine)
	f.want(mine, 0)
	f.want(renewed, 1)
	// Somebody else's token is ignored, not revoked.
	f.issue(1, theirs)
	f.want(theirs, 2)
}

func TestRevoke(t *testing.T) {
	f := newTokens(t)
	a, b := f.issue(1, ""), f.issue(1, "")
	if err := f.Revoke(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	f.want(a, 0)
	f.want(b, 1)
}

func TestOldestTokensGoFirst(t *testing.T) {
	f := newTokens(t)
	other := f.issue(2, "")
	var tokens []string
	for range maxLiveTokens + 1 {
		tokens = append(tokens, f.issue(1, ""))
	}
	f.want(tokens[0], 0)
	f.want(tokens[1], 1)
	f.want(tokens[maxLiveTokens], 1)
	f.want(other, 2)
}

func TestIssueSweepsExpired(t *testing.T) {
	f := newTokens(t)
	f.issue(1, "")
	f.now = f.now.Add(2 * time.Hour)
	f.issue(2, "")
	var n int
	if err := f.db.QueryRow(`SELECT count(*) FROM tokens`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("%d tokens left, %v", n, err)
	}
}
