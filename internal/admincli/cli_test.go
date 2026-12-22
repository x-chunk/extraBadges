package admincli_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"go.mauve.xchunk.org/orbit/internal/admincli"
	"go.mauve.xchunk.org/orbit/internal/modules/badges"
	"go.mauve.xchunk.org/orbit/internal/modules/clients"
	"go.mauve.xchunk.org/orbit/internal/orbittest"
)

type runner struct {
	t     *testing.T
	env   map[string]string
	stdin string
}

func newRunner(t *testing.T) *runner {
	t.Helper()
	d := orbittest.OpenDB(t)
	srv := httptest.NewServer(orbittest.New(t, d, badges.New(d), clients.New(d, clients.Options{TTL: time.Hour})))
	t.Cleanup(srv.Close)
	return &runner{t: t, env: map[string]string{
		"ORBIT_ADMIN_URL":   srv.URL,
		"ORBIT_ADMIN_TOKEN": orbittest.AdminToken,
	}}
}

func (r *runner) run(args ...string) (code int, stdout, stderr string) {
	var out, err bytes.Buffer
	code = admincli.Run(args, admincli.IO{
		In: strings.NewReader(r.stdin), Out: &out, Err: &err,
		Getenv: func(key string) string { return r.env[key] },
	})
	return code, out.String(), err.String()
}

// want runs a command that must succeed and print exactly stdout.
func (r *runner) want(stdout string, args ...string) {
	r.t.Helper()
	code, out, stderr := r.run(args...)
	if code != 0 || out != stdout {
		r.t.Fatalf("orbit admin %q: exit %d\nstdout:\n%s\nwant:\n%s\nstderr: %s", args, code, out, stdout, stderr)
	}
}

// fails runs a command that must fail.
func (r *runner) fails(code int, stderr string, args ...string) {
	r.t.Helper()
	got, out, err := r.run(args...)
	if got != code || out != "" || !strings.Contains(err, stderr) {
		r.t.Fatalf("orbit admin %q: exit %d, stdout %q, stderr %q; want %d %q", args, got, out, err, code, stderr)
	}
}

func TestBadges(t *testing.T) {
	r := newRunner(t)
	const table = "USER  EMOJI                DESCRIPTION\n1     5368324170671202286  Mauve developer\n"
	r.want("USER  EMOJI  DESCRIPTION\n", "badges", "list")
	r.want(table, "badges", "set", "1", "--emoji", "5368324170671202286", "--description", "Mauve developer")
	r.want(table, "badges", "get", "1")
	r.want(table, "badges", "list")
	r.want(`[{"user_id":1,"emoji_id":5368324170671202286,"description":"Mauve developer"}]`+"\n", "--json", "badges", "list")
	// Without --description the current one stays, and an empty one clears it.
	r.want("USER  EMOJI  DESCRIPTION\n1     7      Mauve developer\n", "badges", "set", "1", "--emoji", "7")
	r.want("USER  EMOJI  DESCRIPTION\n1     7      \n", "badges", "set", "1", "--emoji", "7", "--description", "")
	r.want("USER  EMOJI  DESCRIPTION\n2     7      \n", "badges", "set", "2", "--emoji", "7")
	r.want("badge of 2 deleted\n", "badges", "delete", "2")
	r.want("badge of 1 deleted\n", "badges", "delete", "1")
	r.fails(1, "not_found", "badges", "get", "1")
}

func TestFeatures(t *testing.T) {
	r := newRunner(t)
	r.want("no switches, every feature is on\n", "features", "list")
	// The example from the contract.
	const line = "player.online_lyrics  off  versions ≤ 10201  lrclib changed its API\n"
	r.want(line, "features", "disable", "player.online_lyrics", "--max-version-code", "10201", "--note", "lrclib changed its API")
	r.want(line, "features", "list")
	r.want("player.online_lyrics  on  all versions\n", "features", "enable", "player.online_lyrics")

	code, _, stderr := r.run("features", "disable", "plyer")
	if code != 0 || !strings.Contains(stderr, `warning: "plyer" is not in the feature registry`) {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	r.fails(1, "invalid_request", "features", "disable", "a/../b")
}

func TestVersions(t *testing.T) {
	r := newRunner(t)
	const url = "https://github.com/x-mauve/mauve4A/releases/latest"
	r.want("recommended  none\nminimum      none\nrelease_url  "+url+"\n", "versions", "show")
	r.want("recommended  1.0.2 (10205)\nminimum      1.0.0 (10200)\nrelease_url  "+url+"\n",
		"versions", "set", "--recommended", "10205:1.0.2", "--minimum", "10200:1.0.0", "--release-url", url)
	r.fails(1, "minimum: above recommended",
		"versions", "set", "--recommended", "1:a", "--minimum", "2:b", "--release-url", url)
	r.fails(2, "--minimum must look like", "versions", "set", "--minimum", "1.0.0", "--release-url", url)
	r.fails(2, "needs --release-url", "versions", "set")
}

func TestUsersAndStats(t *testing.T) {
	r := newRunner(t)
	r.run("badges", "set", "1", "--emoji", "2")
	r.want("badges                  1\nusers_with_live_tokens  0\nvisible_client_marks    0\n", "stats")
	r.want("badge    {\"emoji_id\":2,\"description\":\"\"}\nclient   none\ntokens   {\"live\":0}\nuser_id  1\n", "users", "show", "1")

	r.fails(1, "aborted", "users", "delete", "1")
	r.stdin = "n\n"
	r.fails(1, "aborted", "users", "delete", "1")
	r.run("badges", "get", "1")
	r.stdin = "y\n"
	r.want("user 1 deleted\n", "users", "delete", "1")
	r.stdin = ""
	r.want("user 1 deleted\n", "users", "delete", "1", "--yes")
	r.fails(1, "not_found", "badges", "get", "1")
}

func TestUsageErrors(t *testing.T) {
	r := newRunner(t)
	r.fails(2, "no command")
	r.fails(2, "unknown command", "badges")
	r.fails(2, "takes one argument, <user_id>", "badges", "get")
	r.fails(2, "takes no arguments", "stats", "1")
	r.fails(2, "positive integer", "badges", "get", "me")
	r.fails(2, "has no flag --note", "badges", "list", "--note", "x")
	r.fails(2, "not defined", "stats", "--nope")
	r.fails(2, "needs --emoji", "badges", "set", "1")
	delete(r.env, "ORBIT_ADMIN_TOKEN")
	r.fails(2, "ORBIT_ADMIN_TOKEN", "stats")
	if code, out, _ := r.run("--help"); code != 0 || !strings.Contains(out, "orbit admin") {
		t.Fatalf("help: exit %d, %q", code, out)
	}
}

func TestServerProblems(t *testing.T) {
	r := newRunner(t)
	r.env["ORBIT_ADMIN_TOKEN"] = "wrong"
	r.fails(1, "unauthorized", "stats")

	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "<html>bad gateway</html>", http.StatusBadGateway)
	}))
	r.fails(1, "status 502", "stats", "--url", proxy.URL)
	proxy.Close()
	r.fails(3, "cannot reach Orbit", "stats", "--url", proxy.URL)
}
