package tasks

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"
)

// The Google endpoints, the browser and the sign-in's wait. Tests replace them.
var (
	googleAuthURL  = realGoogleAuthURL
	googleTokenURL = realGoogleTokenURL
	loginLimit     = 5 * time.Minute
	openBrowser    = openInBrowser
)

const (
	realGoogleAuthURL  = "https://accounts.google.com/o/oauth2/v2/auth"
	realGoogleTokenURL = "https://oauth2.googleapis.com/token"
)

func openInBrowser(ctx context.Context, page string) error {
	if err := realInTest("the browser"); err != nil {
		return err
	}
	return exec.CommandContext(ctx, "/usr/bin/open", page).Run()
}

const (
	googleScope = "https://www.googleapis.com/auth/tasks"
	// The console page where test users are added.
	audienceURL = "https://console.cloud.google.com/auth/audience"
	tokenLimit  = 30 * time.Second
)

type oauthClient struct {
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
}

// tokenAnswer is a successful answer of Google's token endpoint.
type tokenAnswer struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"` // seconds
}

// importClient stores an OAuth client's JSON file in the Keychain.
func importClient(ctx context.Context, path string) error {
	content, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var file struct {
		Installed *oauthClient    `json:"installed"`
		Web       json.RawMessage `json:"web"`
	}
	readable := json.Unmarshal(content, &file) == nil
	switch {
	case readable && file.Web != nil:
		return errors.New("this file is for a Web application client: create a client of type Desktop app and download its JSON file")
	case !readable || file.Installed == nil || file.Installed.ClientID == "":
		return errors.New("this file is not an OAuth client's JSON file: download it from Clients at https://console.cloud.google.com/auth/clients")
	}
	// JSON allows line breaks only as white space, which keychainWrite refuses.
	return keychainWrite(ctx, keychainClient, strings.NewReplacer("\r", " ", "\n", " ").Replace(string(content)))
}

// googleClient gives the stored OAuth client, or ErrNotSetUp.
func googleClient(ctx context.Context) (oauthClient, error) {
	raw := keychainRead(ctx, keychainClient)
	if raw == "" {
		return oauthClient{}, ErrNotSetUp
	}
	var data struct {
		Installed *oauthClient `json:"installed"`
		Web       *oauthClient `json:"web"`
	}
	if json.Unmarshal([]byte(raw), &data) != nil {
		return oauthClient{}, fmt.Errorf("%w: the stored OAuth client is unreadable", ErrNotSetUp)
	}
	switch {
	case data.Installed != nil:
		return *data.Installed, nil
	case data.Web != nil:
		return *data.Web, nil
	}
	return oauthClient{}, fmt.Errorf("%w: the stored OAuth client is unreadable", ErrNotSetUp)
}

// googleRefreshToken gives the stored sign-in, or ErrSignIn.
func googleRefreshToken(ctx context.Context) (string, error) {
	if token := keychainRead(ctx, keychainRefreshToken); token != "" {
		return token, nil
	}
	return "", ErrSignIn
}

// postToken sends a form to Google's token endpoint and gives the HTTP status,
// and the answer when that is 200. A failure's text is dropped, since it may
// repeat the secrets sent.
func postToken(ctx context.Context, form url.Values) (int, tokenAnswer, error) {
	if googleTokenURL == realGoogleTokenURL {
		if err := realInTest("Google's token endpoint"); err != nil {
			return 0, tokenAnswer{}, err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, tokenLimit)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, googleTokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return 0, tokenAnswer{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, tokenAnswer{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	var answer tokenAnswer
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode, answer, nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil || json.Unmarshal(body, &answer) != nil {
		return resp.StatusCode, answer, errors.New("the token endpoint's answer is unreadable")
	}
	return resp.StatusCode, answer, nil
}

// googleLogin signs in through the browser, with PKCE, and stores the refresh
// token. It waits up to loginLimit for the browser's answer.
func googleLogin(ctx context.Context) error {
	if googleAuthURL == realGoogleAuthURL {
		if err := realInTest("Google's sign-in page"); err != nil {
			return err
		}
	}
	client, err := googleClient(ctx)
	if err != nil {
		return err
	}
	verifier, state := randomText(32), randomText(16)

	// Only this computer may answer.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("sign-in failed: %w", err)
	}
	redirect := "http://" + listener.Addr().String() + "/"
	answers := make(chan url.Values, 1)
	server := &http.Server{
		ReadHeaderTimeout: 10 * time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Anything on this computer may ask, so only the answer with the
			// request's state ends the wait.
			query := r.URL.Query()
			if query.Get("state") != state || !query.Has("code") && !query.Has("error") {
				http.NotFound(w, r)
				return
			}
			_, _ = fmt.Fprintln(w, "This window can be closed.")
			select {
			case answers <- query:
			default:
			}
		}),
	}
	go func() { _ = server.Serve(listener) }()
	defer func() { _ = server.Close() }()

	wait, cancel := context.WithTimeout(ctx, loginLimit)
	defer cancel()
	page := googleAuthURL + "?" + url.Values{
		"client_id":             {client.ClientID},
		"redirect_uri":          {redirect},
		"response_type":         {"code"},
		"scope":                 {googleScope},
		"access_type":           {"offline"},
		"prompt":                {"select_account consent"},
		"code_challenge":        {challenge(verifier)},
		"code_challenge_method": {"S256"},
		"state":                 {state},
	}.Encode()
	if err := openBrowser(wait, page); err != nil {
		return fmt.Errorf("sign-in failed: the browser didn't open: %w", err)
	}
	var answer url.Values
	select {
	case answer = <-answers:
	case <-wait.Done():
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf(`sign-in failed: no answer from the browser within %d minutes. If Google showed "Error 403: access_denied", add your Google account under Test users at %s`, int(loginLimit.Minutes()), audienceURL)
	}
	_ = server.Close()

	switch {
	case answer.Get("error") == "access_denied":
		return errors.New("sign-in failed: access denied. Add your Google account under Test users at " + audienceURL + ", then sign in again")
	case answer.Get("code") == "":
		return fmt.Errorf("sign-in failed: %q", answer.Get("error"))
	}
	status, token, err := postToken(ctx, url.Values{
		"client_id":     {client.ClientID},
		"client_secret": {client.ClientSecret},
		"code":          {answer.Get("code")},
		"code_verifier": {verifier},
		"redirect_uri":  {redirect},
		"grant_type":    {"authorization_code"},
	})
	switch {
	case err != nil:
		return fmt.Errorf("sign-in failed: %w", err)
	case status != http.StatusOK:
		return fmt.Errorf("sign-in failed with HTTP %d", status)
	case token.RefreshToken == "":
		return errors.New("sign-in failed: Google sent no refresh token")
	}
	return keychainWrite(ctx, keychainRefreshToken, token.RefreshToken)
}

// randomText is n random bytes as URL-safe text.
func randomText(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// challenge is the PKCE challenge of a verifier.
func challenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}
