package tasks

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const testClient = `{"installed":{"client_id":"cid","client_secret":"csecret"}}`

func clientFile(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "client.json")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestImportClient(t *testing.T) {
	k := stubSecurity(t)
	file := `{"installed":{"client_id":"id\" -a x; delete-keychain","client_secret":"a\\b"},` + "\r\n" + `"x":1}`
	if err := importClient(t.Context(), clientFile(t, file)); err != nil {
		t.Fatal(err)
	}
	want := addLine("client", `{\"installed\":{\"client_id\":\"id\\\" -a x; delete-keychain\",\"client_secret\":\"a\\\\b\"},  \"x\":1}`)
	if got := k.input(); got != want {
		t.Errorf("standard input %q, want %q", got, want)
	}
}

func TestImportClientRefuses(t *testing.T) {
	for name, file := range map[string]string{
		"web client":   `{"web":{"client_id":"id","client_secret":"csecret"}}`,
		"not JSON":     `not JSON csecret`,
		"no client ID": `{"installed":{"client_secret":"csecret"}}`,
		"too long":     `{"installed":{"client_id":"id","client_secret":"csecret` + strings.Repeat("x", 4000) + `"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			k := stubSecurity(t)
			err := importClient(t.Context(), clientFile(t, file))
			if err == nil {
				t.Fatal("the file was stored")
			}
			if strings.Contains(err.Error(), "csecret") {
				t.Errorf("the error %q holds the secret", err)
			}
			if k.calls() != nil {
				t.Errorf("security ran: %q", k.calls())
			}
		})
	}
	stubSecurity(t)
	if importClient(t.Context(), filepath.Join(t.TempDir(), "missing.json")) == nil {
		t.Error("a missing file was imported")
	}
}

func TestGoogleClient(t *testing.T) {
	k := stubSecurity(t)
	if _, err := googleClient(t.Context()); !errors.Is(err, ErrNotSetUp) {
		t.Errorf("no client: %v", err)
	}
	k.store("client", "not JSON")
	if _, err := googleClient(t.Context()); !errors.Is(err, ErrNotSetUp) {
		t.Errorf("an unreadable client: %v", err)
	}
	k.store("client", `{"web":{"client_id":"w","client_secret":"s"}}`)
	if c, err := googleClient(t.Context()); err != nil || c != (oauthClient{"w", "s"}) {
		t.Errorf("a web client: %v %v", c, err)
	}
	k.store("client", testClient)
	if c, err := googleClient(t.Context()); err != nil || c != (oauthClient{"cid", "csecret"}) {
		t.Errorf("a desktop client: %v %v", c, err)
	}
}

func TestGoogleRefreshToken(t *testing.T) {
	k := stubSecurity(t)
	if _, err := googleRefreshToken(t.Context()); !errors.Is(err, ErrSignIn) {
		t.Errorf("no sign-in: %v", err)
	}
	k.store("refresh_token", "1//token\n")
	if token, err := googleRefreshToken(t.Context()); err != nil || token != "1//token" {
		t.Errorf("token %q, %v", token, err)
	}
}

// fakeGoogle is the token endpoint and the browser of a sign-in.
type fakeGoogle struct {
	keychain *fakeKeychain
	mu       sync.Mutex
	pages    []string     // what the browser opened
	forms    []url.Values // what the token endpoint got
	status   int          // the token endpoint's answer
	body     string
	// answer is the query the browser sends back for the sent one, or "" for
	// none.
	answer func(sent url.Values) string
}

func stubGoogle(t *testing.T) *fakeGoogle {
	t.Helper()
	g := &fakeGoogle{keychain: stubSecurity(t), status: http.StatusOK}
	g.keychain.store("client", testClient)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Error(err)
		}
		g.mu.Lock()
		defer g.mu.Unlock()
		g.forms = append(g.forms, r.PostForm)
		w.WriteHeader(g.status)
		if g.status == http.StatusBadRequest {
			_, _ = io.WriteString(w, r.PostForm.Encode())
		}
		_, _ = io.WriteString(w, g.body)
	}))
	t.Cleanup(server.Close)

	oldAuth, oldToken, oldOpen, oldLimit := googleAuthURL, googleTokenURL, openBrowser, loginLimit
	t.Cleanup(func() { googleAuthURL, googleTokenURL, openBrowser, loginLimit = oldAuth, oldToken, oldOpen, oldLimit })
	googleAuthURL = "https://auth.invalid/auth"
	googleTokenURL = server.URL
	openBrowser = func(_ context.Context, page string) error {
		g.mu.Lock()
		g.pages = append(g.pages, page)
		g.mu.Unlock()
		u, err := url.Parse(page)
		if err != nil {
			return err
		}
		sent := u.Query()
		// The browser asks for the icon first, which isn't the answer. An answer
		// may hold more than one query, one per line.
		requests := []string{sent.Get("redirect_uri") + "favicon.ico"}
		for query := range strings.Lines(g.answer(sent)) {
			requests = append(requests, sent.Get("redirect_uri")+"?"+strings.TrimSpace(query))
		}
		for _, request := range requests {
			resp, err := http.Get(request)
			if err != nil {
				return err
			}
			_ = resp.Body.Close()
		}
		return nil
	}
	return g
}

// tokenForms gives what the token endpoint got.
func (g *fakeGoogle) tokenForms() []url.Values {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.forms
}

// sent is the query of the page the browser opened.
func (g *fakeGoogle) sent(t *testing.T) url.Values {
	t.Helper()
	if len(g.pages) != 1 {
		t.Fatalf("the browser opened %q", g.pages)
	}
	u, err := url.Parse(g.pages[0])
	if err != nil {
		t.Fatal(err)
	}
	return u.Query()
}

// checkSecrets fails when a secret is in the error, in an argument of
// security or the browser, or anywhere when a sign-in failed.
func (g *fakeGoogle) checkSecrets(t *testing.T, err error, secrets ...string) {
	t.Helper()
	secrets = append(secrets, "csecret")
	for _, form := range g.tokenForms() {
		secrets = append(secrets, form.Get("code"), form.Get("code_verifier"))
	}
	var places []string
	if err != nil {
		places = append(places, err.Error())
	}
	for _, call := range g.keychain.calls() {
		places = append(places, strings.Join(call, " "))
	}
	places = append(places, g.pages...)
	for _, place := range places {
		for _, secret := range secrets {
			if secret != "" && strings.Contains(place, secret) {
				t.Errorf("%q holds the secret %q", place, secret)
			}
		}
	}
}

// closed fails unless nothing listens at the redirect address any more.
func closed(t *testing.T, redirect string) {
	t.Helper()
	u, err := url.Parse(redirect)
	if err != nil {
		t.Fatal(err)
	}
	if conn, err := net.DialTimeout("tcp", u.Host, time.Second); err == nil {
		_ = conn.Close()
		t.Error("the listener is still open")
	}
}

func TestGoogleLogin(t *testing.T) {
	g := stubGoogle(t)
	g.body = `{"access_token":"atsecret","refresh_token":"1//rtsecret\"t\\x -a y","expires_in":3599}`
	g.answer = func(sent url.Values) string {
		return url.Values{"code": {"the-code"}, "state": {sent.Get("state")}}.Encode()
	}
	if err := googleLogin(t.Context()); err != nil {
		t.Fatal(err)
	}
	sent := g.sent(t)
	for name, want := range map[string]string{
		"client_id": "cid", "response_type": "code", "scope": googleScope, "access_type": "offline",
		"code_challenge_method": "S256",
	} {
		if got := sent.Get(name); got != want {
			t.Errorf("%s %q, want %q", name, got, want)
		}
	}
	redirect, err := url.Parse(sent.Get("redirect_uri"))
	if err != nil || redirect.Scheme != "http" || redirect.Hostname() != "127.0.0.1" || redirect.Port() == "" {
		t.Errorf("redirect_uri %q", sent.Get("redirect_uri"))
	}
	if len(sent.Get("state")) < 16 {
		t.Errorf("state %q", sent.Get("state"))
	}
	if len(g.tokenForms()) != 1 {
		t.Fatalf("%d token requests", len(g.tokenForms()))
	}
	form := g.tokenForms()[0]
	for name, want := range map[string]string{
		"client_id": "cid", "client_secret": "csecret", "code": "the-code",
		"redirect_uri": sent.Get("redirect_uri"), "grant_type": "authorization_code",
	} {
		if got := form.Get(name); got != want {
			t.Errorf("token request: %s %q, want %q", name, got, want)
		}
	}
	verifier := form.Get("code_verifier")
	if len(verifier) < 43 || challenge(verifier) != sent.Get("code_challenge") {
		t.Errorf("the verifier %q doesn't match the challenge %q", verifier, sent.Get("code_challenge"))
	}
	if got, want := g.keychain.input(), addLine("refresh_token", `1//rtsecret\"t\\x -a y`); got != want {
		t.Errorf("standard input %q, want %q", got, want)
	}
	g.checkSecrets(t, nil, "rtsecret", "atsecret")
	closed(t, sent.Get("redirect_uri"))
}

func TestGoogleLoginFails(t *testing.T) {
	answer := func(sent url.Values) string {
		return url.Values{"code": {"the-code"}, "state": {sent.Get("state")}}.Encode()
	}
	for _, c := range []struct {
		name   string
		answer func(url.Values) string
		status int
		body   string
		fail   bool // the Keychain refuses
		want   string
		tokens int // requests to the token endpoint
	}{
		{name: "access denied", answer: func(sent url.Values) string {
			return url.Values{"error": {"access_denied"}, "state": {sent.Get("state")}}.Encode()
		}, want: "Test users at https://console.cloud.google.com/auth/audience"},
		{name: "refused code", answer: answer, status: http.StatusBadRequest, want: "HTTP 400", tokens: 1},
		{name: "error page", answer: answer, status: http.StatusInternalServerError,
			body: "<html>secret page</html>", want: "HTTP 500", tokens: 1},
		{name: "unreadable answer", answer: answer, body: "<html>secret page</html>", want: "unreadable", tokens: 1},
		{name: "no refresh token", answer: answer, body: `{"access_token":"atsecret"}`, want: "no refresh token", tokens: 1},
		{name: "token with a line break", answer: answer,
			body: `{"refresh_token":"rtsecret\n-a x; delete-keychain"}`, want: "line break", tokens: 1},
		{name: "token too long", answer: answer,
			body: `{"refresh_token":"rtsecret` + strings.Repeat("x", 4000) + `"}`, want: "too long", tokens: 1},
		{name: "keychain fails", answer: answer, body: `{"refresh_token":"rtsecret-token"}`, fail: true,
			want: "storing the refresh_token failed", tokens: 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			g := stubGoogle(t)
			g.answer, g.body = c.answer, c.body
			if c.status != 0 {
				g.status = c.status
			}
			if c.fail {
				g.keychain.fail()
			}
			err := googleLogin(t.Context())
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error %v, want %q", err, c.want)
			}
			if len(g.tokenForms()) != c.tokens {
				t.Errorf("%d token requests, want %d", len(g.tokenForms()), c.tokens)
			}
			if !c.fail && g.keychain.input() != "" {
				t.Errorf("stored %q", g.keychain.input())
			}
			g.checkSecrets(t, err, "rtsecret", "atsecret", "secret page")
			closed(t, g.sent(t).Get("redirect_uri"))
		})
	}
}

func TestGoogleLoginWrongState(t *testing.T) {
	// Requests without the right state, from anything else on this computer,
	// don't end the sign-in.
	g := stubGoogle(t)
	g.body = `{"refresh_token":"rtsecret-token"}`
	g.answer = func(sent url.Values) string {
		return "error=access_denied&state=wrong\ncode=other-code\n" +
			url.Values{"code": {"the-code"}, "state": {sent.Get("state")}}.Encode()
	}
	if err := googleLogin(t.Context()); err != nil {
		t.Fatal(err)
	}
	if forms := g.tokenForms(); len(forms) != 1 || forms[0].Get("code") != "the-code" {
		t.Errorf("token requests %v", forms)
	}
	if got, want := g.keychain.input(), addLine("refresh_token", "rtsecret-token"); got != want {
		t.Errorf("standard input %q, want %q", got, want)
	}
}

func TestGoogleLoginTimeout(t *testing.T) {
	g := stubGoogle(t)
	g.answer = func(url.Values) string { return "" }
	loginLimit = 50 * time.Millisecond
	err := googleLogin(t.Context())
	if err == nil || !strings.Contains(err.Error(), "no answer from the browser within 0 minutes") {
		t.Fatalf("error %v", err)
	}
	if len(g.tokenForms()) != 0 {
		t.Errorf("%d token requests", len(g.tokenForms()))
	}
	closed(t, g.sent(t).Get("redirect_uri"))
}

func TestGoogleLoginNotSetUp(t *testing.T) {
	g := stubGoogle(t)
	g.keychain.store("client", "")
	if err := googleLogin(t.Context()); !errors.Is(err, ErrNotSetUp) {
		t.Errorf("error %v", err)
	}
	if len(g.pages) != 0 {
		t.Errorf("the browser opened %q", g.pages)
	}
}

func TestPostToken(t *testing.T) {
	g := stubGoogle(t)
	g.body = `{"access_token":"at","expires_in":3599}`
	status, answer, err := postToken(t.Context(), url.Values{"grant_type": {"refresh_token"}, "refresh_token": {"rt"}})
	if err != nil || status != http.StatusOK || answer != (tokenAnswer{AccessToken: "at", ExpiresIn: 3599}) {
		t.Errorf("%d %+v %v", status, answer, err)
	}
	if got := g.tokenForms()[0].Get("refresh_token"); got != "rt" {
		t.Errorf("sent %q", got)
	}
	g.status = http.StatusUnauthorized
	status, _, err = postToken(t.Context(), url.Values{})
	if err != nil || status != http.StatusUnauthorized {
		t.Errorf("a refused token: %d %v", status, err)
	}
}
