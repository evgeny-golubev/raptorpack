package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// googleRequest is a request that the fake API got.
type googleRequest struct {
	method, path, auth, contentType, body string
	query                                 url.Values
}

// fakeGoogleAPI is the Google Tasks API, with the token endpoint and Keychain
// of stubGoogle holding a sign-in.
type fakeGoogleAPI struct {
	*fakeGoogle
	mu   sync.Mutex
	reqs []googleRequest
}

func stubGoogleAPI(t *testing.T, handle http.HandlerFunc) *fakeGoogleAPI {
	t.Helper()
	a := &fakeGoogleAPI{fakeGoogle: stubGoogle(t)}
	a.keychain.store("refresh_token", "1//rtsecret")
	a.body = `{"access_token":"atsecret","expires_in":3599}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		a.mu.Lock()
		a.reqs = append(a.reqs, googleRequest{
			method: r.Method, path: strings.TrimPrefix(r.URL.EscapedPath(), "/tasks/v1"),
			auth: r.Header.Get("Authorization"), contentType: r.Header.Get("Content-Type"),
			body: string(body), query: r.URL.Query(),
		})
		a.mu.Unlock()
		handle(w, r)
	}))
	t.Cleanup(server.Close)
	oldAPI, oldLimit := googleAPI, googleLimit
	t.Cleanup(func() { googleAPI, googleLimit = oldAPI, oldLimit })
	googleAPI = server.URL + "/tasks/v1"
	return a
}

func (a *fakeGoogleAPI) requests() []googleRequest {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.reqs
}

// googleAnswer gives each API request the same answer.
func googleAnswer(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

// googlePages answers by path, showCompleted and pageToken.
func googlePages(t *testing.T, bodies map[string]string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		key := strings.TrimPrefix(r.URL.EscapedPath(), "/tasks/v1") + " " + q.Get("showCompleted") + " " + q.Get("pageToken")
		body, ok := bodies[key]
		if !ok {
			t.Errorf("unexpected request %q", key)
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, body)
	}
}

func TestGoogleTasks(t *testing.T) {
	a := stubGoogleAPI(t, googlePages(t, map[string]string{
		"/users/@me/lists  ":    `{"items":[{"id":"L1","title":"Work"}],"nextPageToken":"lp2"}`,
		"/users/@me/lists  lp2": `{"items":[{"id":"L/2","title":"Home"}]}`,
		"/lists/L1/tasks false ": `{"items":[
			{"id":"t2","title":"Second","position":"00002","due":"2026-12-20T00:00:00.000Z","notes":"n"},
			{"id":"s1","title":"Step","position":"00001","parent":"t1","status":"needsAction"}
		],"nextPageToken":"tp2"}`,
		"/lists/L1/tasks false tp2": `{"items":[{"id":"t1","title":"First","position":"00001"}]}`,
		"/lists/L%2F2/tasks false ": `{}`,
	}))
	lists, err := google{}.Tasks(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	want := []list{
		{ID: "L1", Title: "Work", Tasks: []task{
			{ID: "s1", Title: "Step", Parent: "t1", Status: statusOpen},
			{ID: "t1", Title: "First", Status: statusOpen},
			{ID: "t2", Title: "Second", Due: "2026-12-20", Notes: "n", Status: statusOpen},
		}},
		{ID: "L/2", Title: "Home", Tasks: []task{}},
	}
	if !reflect.DeepEqual(lists, want) {
		t.Errorf("lists %+v\nwant %+v", lists, want)
	}

	forms := a.tokenForms()
	if len(forms) != 1 {
		t.Fatalf("%d token requests", len(forms))
	}
	wantForm := url.Values{
		"client_id": {"cid"}, "client_secret": {"csecret"}, "refresh_token": {"1//rtsecret"}, "grant_type": {"refresh_token"},
	}
	if !reflect.DeepEqual(forms[0], wantForm) {
		t.Errorf("token form %v", forms[0])
	}
	reqs := a.requests()
	if len(reqs) != 5 {
		t.Fatalf("%d API requests", len(reqs))
	}
	for _, r := range reqs {
		if r.method != http.MethodGet || r.auth != "Bearer atsecret" || r.query.Get("maxResults") != "100" {
			t.Errorf("request %+v", r)
		}
	}
	if q := reqs[1].query; q.Get("pageToken") != "lp2" {
		t.Errorf("the second page of lists asked with %v", q)
	}
	for _, r := range reqs[2:] {
		if q := r.query; q.Get("showCompleted") != "false" || q.Get("showHidden") != "false" || q.Has("completedMin") {
			t.Errorf("open tasks asked with %v", q)
		}
	}
	if q := reqs[3].query; q.Get("pageToken") != "tp2" {
		t.Errorf("the second page of tasks asked with %v", q)
	}
	a.checkSecrets(t, nil, "rtsecret", "atsecret")
}

func TestGoogleTasksCompleted(t *testing.T) {
	oldLocal := time.Local
	time.Local = time.FixedZone("test", -5*60*60)
	t.Cleanup(func() { time.Local = oldLocal })
	a := stubGoogleAPI(t, googlePages(t, map[string]string{
		"/users/@me/lists  ":     `{"items":[{"id":"L1","title":"Work"}]}`,
		"/lists/L1/tasks false ": `{"items":[{"id":"t1","title":"Open"}]}`,
		"/lists/L1/tasks true ": `{"items":[
			{"id":"d1","title":"Done","status":"completed","completed":"2026-12-17T02:30:00.000Z","parent":"t1"}
		],"nextPageToken":"cp2"}`,
		"/lists/L1/tasks true cp2": `{"items":[
			{"id":"o1","title":"Open again","status":"needsAction"},
			{"id":"d2","title":"No time","status":"completed"},
			{"id":"d3","title":"Odd time","status":"completed","completed":"yesterday"}
		]}`,
	}))
	lists, err := google{}.Tasks(t.Context(), "2026-12-10")
	if err != nil {
		t.Fatal(err)
	}
	want := []list{{ID: "L1", Title: "Work", Tasks: []task{
		{ID: "t1", Title: "Open", Status: statusOpen},
		{ID: "d1", Title: "Done", Parent: "t1", Status: statusCompleted, Completed: "2026-12-16"},
		{ID: "d3", Title: "Odd time", Status: statusCompleted},
	}}}
	if !reflect.DeepEqual(lists, want) {
		t.Errorf("lists %+v\nwant %+v", lists, want)
	}
	reqs := a.requests()
	if len(reqs) != 4 {
		t.Fatalf("%d API requests", len(reqs))
	}
	for _, r := range reqs[2:] {
		q := r.query
		if q.Get("showCompleted") != "true" || q.Get("showHidden") != "true" || q.Get("completedMin") != "2026-12-10T00:00:00.000Z" {
			t.Errorf("completed tasks asked with %v", q)
		}
	}
	if len(a.tokenForms()) != 1 {
		t.Errorf("%d token requests", len(a.tokenForms()))
	}
}

// googleJSONBody is a request's JSON body.
func googleJSONBody(t *testing.T, r googleRequest) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal([]byte(r.body), &body); err != nil {
		t.Fatalf("body %q: %v", r.body, err)
	}
	return body
}

func TestGoogleAdd(t *testing.T) {
	a := stubGoogleAPI(t, googleAnswer(http.StatusOK, `{"id":"new1","title":"x"}`))
	id, err := google{}.Add(t.Context(), "L/1",
		task{Title: `Call "Bob" & co`, Due: "2026-12-20", Notes: "n", Parent: "t1", Priority: "A"}, "s2")
	if err != nil || id != "new1" {
		t.Fatalf("id %q, %v", id, err)
	}
	id, err = google{}.Add(t.Context(), "L1", task{Title: "Plain"}, "")
	if err != nil || id != "new1" {
		t.Fatalf("id %q, %v", id, err)
	}
	reqs := a.requests()
	if len(reqs) != 2 {
		t.Fatalf("%d API requests", len(reqs))
	}
	full, plain := reqs[0], reqs[1]
	if full.method != http.MethodPost || full.path != "/lists/L%2F1/tasks" || full.contentType != "application/json" ||
		full.auth != "Bearer atsecret" {
		t.Errorf("request %+v", full)
	}
	if !reflect.DeepEqual(full.query, url.Values{"parent": {"t1"}, "previous": {"s2"}}) {
		t.Errorf("query %v", full.query)
	}
	wantFull := map[string]any{"title": `Call "Bob" & co`, "due": "2026-12-20T00:00:00.000Z", "notes": "n"}
	if got := googleJSONBody(t, full); !reflect.DeepEqual(got, wantFull) {
		t.Errorf("body %v", got)
	}
	if plain.path != "/lists/L1/tasks" || len(plain.query) != 0 {
		t.Errorf("request %+v", plain)
	}
	if got := googleJSONBody(t, plain); !reflect.DeepEqual(got, map[string]any{"title": "Plain"}) {
		t.Errorf("body %v", got)
	}
	if len(a.tokenForms()) != 2 {
		t.Errorf("%d token requests, want one per command", len(a.tokenForms()))
	}
}

func TestGoogleAddNoID(t *testing.T) {
	stubGoogleAPI(t, googleAnswer(http.StatusOK, `{}`))
	if _, err := (google{}).Add(t.Context(), "L1", task{Title: "x"}, ""); err == nil || !strings.Contains(err.Error(), "no task ID") {
		t.Errorf("error %v", err)
	}
}

// Only Google's 4xx answer is a refusal: after the others the task may be there.
func TestGoogleAddRefused(t *testing.T) {
	for status, want := range map[int]bool{
		http.StatusBadRequest: true, http.StatusUnauthorized: true, http.StatusTooManyRequests: true,
		http.StatusInternalServerError: false, http.StatusServiceUnavailable: false, http.StatusOK: false,
	} {
		body := `{"error":{"message":"no"}}`
		if status == http.StatusOK {
			body = "<html>"
		}
		stubGoogleAPI(t, googleAnswer(status, body))
		_, err := google{}.Add(t.Context(), "L1", task{Title: "x"}, "")
		if err == nil || errors.As(err, new(refused)) != want {
			t.Errorf("HTTP %d: error %v, refused %v", status, err, !want)
		}
	}
}

func TestGoogleUpdate(t *testing.T) {
	for _, c := range []struct {
		name   string
		change change
		want   map[string]any
	}{
		{"title and due", change{Title: ptr("New"), Due: ptr("2026-12-21")},
			map[string]any{"title": "New", "due": "2026-12-21T00:00:00.000Z"}},
		{"cleared due", change{Due: ptr(""), Notes: ptr("")}, map[string]any{"due": nil, "notes": ""}},
		{"completed", change{Status: ptr(statusCompleted)}, map[string]any{"status": "completed"}},
		{"opened again", change{Status: ptr(statusOpen)}, map[string]any{"status": "needsAction", "completed": nil}},
		{"priority only", change{Priority: ptr("A")}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := stubGoogleAPI(t, googleAnswer(http.StatusOK, `{"id":"t/1"}`))
			if err := (google{}).Update(t.Context(), "L1", "t/1", c.change); err != nil {
				t.Fatal(err)
			}
			reqs := a.requests()
			if c.want == nil {
				if len(reqs) != 0 || len(a.tokenForms()) != 0 {
					t.Errorf("%d API and %d token requests", len(reqs), len(a.tokenForms()))
				}
				return
			}
			if len(reqs) != 1 {
				t.Fatalf("%d API requests", len(reqs))
			}
			r := reqs[0]
			if r.method != http.MethodPatch || r.path != "/lists/L1/tasks/t%2F1" || r.auth != "Bearer atsecret" {
				t.Errorf("request %+v", r)
			}
			if got := googleJSONBody(t, r); !reflect.DeepEqual(got, c.want) {
				t.Errorf("body %v, want %v", got, c.want)
			}
		})
	}
}

func TestGoogleDelete(t *testing.T) {
	a := stubGoogleAPI(t, googleAnswer(http.StatusNoContent, ""))
	if err := (google{}).Delete(t.Context(), "L1", "t1"); err != nil {
		t.Fatal(err)
	}
	reqs := a.requests()
	if len(reqs) != 1 || reqs[0].method != http.MethodDelete || reqs[0].path != "/lists/L1/tasks/t1" ||
		reqs[0].auth != "Bearer atsecret" || reqs[0].body != "" {
		t.Errorf("requests %+v", reqs)
	}
}

func TestGoogleMove(t *testing.T) {
	a := stubGoogleAPI(t, googleAnswer(http.StatusOK, `{"id":"x"}`))
	if _, err := (google{}).Move(t.Context(), "L1", "t1", "L2"); err == nil {
		t.Error("moved")
	}
	if len(a.requests()) != 0 || len(a.tokenForms()) != 0 {
		t.Errorf("%d API and %d token requests", len(a.requests()), len(a.tokenForms()))
	}
}

// googleCommands runs each command that needs a token.
var googleCommands = map[string]func(context.Context) error{
	"tasks": func(ctx context.Context) error { _, err := (google{}).Tasks(ctx, "2026-12-10"); return err },
	"add":   func(ctx context.Context) error { _, err := (google{}).Add(ctx, "L1", task{Title: "x"}, ""); return err },
	"update": func(ctx context.Context) error {
		return (google{}).Update(ctx, "L1", "t1", change{Title: ptr("x")})
	},
	"delete": func(ctx context.Context) error { return (google{}).Delete(ctx, "L1", "t1") },
}

func TestGoogleSignIn(t *testing.T) {
	for _, c := range []struct {
		name   string
		setup  func(a *fakeGoogleAPI)
		is     error // nil for neither ErrSignIn nor ErrNotSetUp
		want   string
		tokens int
		reads  int  // Keychain reads
		every  bool // tried with every command, not just tasks
	}{
		{name: "not set up", setup: func(a *fakeGoogleAPI) { a.keychain.store("client", "") },
			is: ErrNotSetUp, reads: 1},
		{name: "not signed in", setup: func(a *fakeGoogleAPI) { a.keychain.store("refresh_token", "") },
			is: ErrSignIn, reads: 2},
		{name: "expired", setup: func(a *fakeGoogleAPI) {
			a.status, a.body = http.StatusBadRequest, `{"error":"invalid_grant","error_description":"Token has been expired or revoked."}`
		}, is: errSignInExpired, want: "sign-in expired", tokens: 1, reads: 2, every: true},
		{name: "refused", setup: func(a *fakeGoogleAPI) {
			a.status, a.body = http.StatusUnauthorized, `{"error":"invalid_client"} csecret 1//rtsecret`
		}, is: errSignInExpired, want: "sign-in expired", tokens: 1, reads: 2},
		{name: "token error page", setup: func(a *fakeGoogleAPI) {
			a.status, a.body = http.StatusInternalServerError, "<html>secret page 1//rtsecret</html>"
		}, want: "HTTP 500", tokens: 1, reads: 2},
		{name: "unreadable token", setup: func(a *fakeGoogleAPI) { a.body = "<html>secret page</html>" },
			want: "unreadable", tokens: 1, reads: 2},
		{name: "no access token", setup: func(a *fakeGoogleAPI) { a.body = `{"expires_in":3599}` },
			want: "no access token", tokens: 1, reads: 2},
	} {
		for command, run := range googleCommands {
			if command != "tasks" && !c.every {
				continue
			}
			t.Run(c.name+"/"+command, func(t *testing.T) {
				a := stubGoogleAPI(t, googleAnswer(http.StatusOK, `{}`))
				c.setup(a)
				err := run(t.Context())
				if err == nil {
					t.Fatal("no error")
				}
				if c.is != nil && !errors.Is(err, c.is) {
					t.Errorf("error %v, want %v", err, c.is)
				}
				if c.is == nil && (errors.Is(err, ErrSignIn) || errors.Is(err, ErrNotSetUp)) {
					t.Errorf("error %v asks for a sign-in or setup", err)
				}
				if !strings.Contains(err.Error(), c.want) {
					t.Errorf("error %v, want %q", err, c.want)
				}
				if len(a.tokenForms()) != c.tokens || len(a.requests()) != 0 {
					t.Errorf("%d token and %d API requests", len(a.tokenForms()), len(a.requests()))
				}
				calls := a.keychain.calls()
				if len(calls) != c.reads {
					t.Fatalf("Keychain calls %q", calls)
				}
				for i, account := range []string{"client", "refresh_token"}[:c.reads] {
					if calls[i][4] != account {
						t.Errorf("Keychain read %d is %q, want %q", i, calls[i][4], account)
					}
				}
				a.checkSecrets(t, err, "rtsecret", "atsecret", "secret page")
			})
		}
	}
}

func TestGoogleErrors(t *testing.T) {
	for _, c := range []struct {
		name   string
		handle http.HandlerFunc
		want   string
	}{
		{"error page", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = io.WriteString(w, "<html>secret page: "+r.Header.Get("Authorization")+"</html>")
		}, "google tasks answered HTTP 502"},
		{"Google's message", googleAnswer(http.StatusForbidden,
			`{"error":{"code":403,"message":"Google Tasks API has not been used\nin project 1."}}`),
			"HTTP 403: Google Tasks API has not been used in project 1."},
		{"message with the token", googleAnswer(http.StatusBadRequest, `{"error":{"message":"bad token atsecret"}}`),
			"HTTP 400: bad token [token]"},
		{"refused access token", googleAnswer(http.StatusUnauthorized, `{"error":{"message":"Invalid Credentials"}}`),
			"HTTP 401: Invalid Credentials"},
		{"unreadable answer", googleAnswer(http.StatusOK, "<html>secret page</html>"), "unreadable"},
		{"empty answer", googleAnswer(http.StatusOK, ""), "unreadable"},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := stubGoogleAPI(t, c.handle)
			_, err := google{}.Tasks(t.Context(), "")
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error %v, want %q", err, c.want)
			}
			if errors.Is(err, ErrSignIn) {
				t.Errorf("error %v asks for a sign-in", err)
			}
			a.checkSecrets(t, err, "rtsecret", "atsecret", "secret page")
		})
	}
}

func TestGoogleUnreachable(t *testing.T) {
	a := stubGoogleAPI(t, googleAnswer(http.StatusOK, `{}`))
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	googleAPI = closed.URL
	err := (google{}).Delete(t.Context(), "L1", "t1")
	if err == nil {
		t.Fatal("no error")
	}
	a.checkSecrets(t, err, "rtsecret", "atsecret")
}

func TestGoogleCancelled(t *testing.T) {
	a := stubGoogleAPI(t, googleAnswer(http.StatusOK, `{}`))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for command, run := range googleCommands {
		err := run(ctx)
		if !errors.Is(err, context.Canceled) || errors.Is(err, ErrSignIn) || errors.Is(err, ErrNotSetUp) {
			t.Errorf("%s: error %v", command, err)
		}
	}
	if len(a.tokenForms()) != 0 || len(a.requests()) != 0 {
		t.Errorf("%d token and %d API requests", len(a.tokenForms()), len(a.requests()))
	}
}

func TestGoogleTimeLimit(t *testing.T) {
	a := stubGoogleAPI(t, func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	// Long enough for the stub Keychain's two reads, which the limit covers too.
	googleLimit = time.Second
	start := time.Now()
	_, err := google{}.Tasks(t.Context(), "")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error %v", err)
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("took %v", took)
	}
	a.checkSecrets(t, err, "rtsecret", "atsecret")
}
