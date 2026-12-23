package tasks

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// The Google Tasks API and the time a command may take. Tests replace them.
var (
	googleAPI   = realGoogleAPI
	googleLimit = 30 * time.Second
)

const realGoogleAPI = "https://tasks.googleapis.com/tasks/v1"

// googleTask is a task as the Google Tasks API gives it.
type googleTask struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Due       string `json:"due"`
	Notes     string `json:"notes"`
	Parent    string `json:"parent"`
	Status    string `json:"status"`
	Position  string `json:"position"`
	Completed string `json:"completed"`
}

// google is Google Tasks. Every command gets a new access token, as in 1.x.
type google struct{}

var _ Provider = google{}

func (google) Tasks(ctx context.Context, since string) ([]list, error) {
	ctx, cancel := context.WithTimeout(ctx, googleLimit)
	defer cancel()
	token, err := googleAccessToken(ctx)
	if err != nil {
		return nil, err
	}
	lists, err := googlePaged[list](ctx, token, "/users/@me/lists", url.Values{"maxResults": {"100"}})
	if err != nil {
		return nil, err
	}
	for i, l := range lists {
		path := googleTaskPath(l.ID, "")
		open, err := googlePaged[googleTask](ctx, token, path,
			url.Values{"showCompleted": {"false"}, "showHidden": {"false"}, "maxResults": {"100"}})
		if err != nil {
			return nil, err
		}
		slices.SortStableFunc(open, func(a, b googleTask) int { return strings.Compare(a.Position, b.Position) })
		tasks := make([]task, 0, len(open))
		for _, t := range open {
			tasks = append(tasks, t.task())
		}
		if since != "" {
			// The completedMin filter also drops open tasks, so completed tasks need a request of their own.
			done, err := googlePaged[googleTask](ctx, token, path, url.Values{
				"showCompleted": {"true"}, "showHidden": {"true"}, "maxResults": {"100"},
				"completedMin": {since + "T00:00:00.000Z"},
			})
			if err != nil {
				return nil, err
			}
			for _, t := range done {
				if t.Status == statusCompleted && t.Completed != "" {
					item := t.task()
					item.Completed = googleLocalDay(t.Completed)
					tasks = append(tasks, item)
				}
			}
		}
		lists[i].Tasks = tasks
	}
	return lists, nil
}

func (google) Add(ctx context.Context, listID string, t task, previous string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, googleLimit)
	defer cancel()
	token, err := googleAccessToken(ctx)
	if err != nil {
		return "", err
	}
	body := map[string]any{"title": t.Title}
	if t.Due != "" {
		body["due"] = googleDue(t.Due)
	}
	if t.Notes != "" {
		body["notes"] = t.Notes
	}
	query := url.Values{}
	if t.Parent != "" {
		query.Set("parent", t.Parent)
	}
	if previous != "" {
		query.Set("previous", previous)
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := googleCall(ctx, token, http.MethodPost, googleTaskPath(listID, ""), query, body, &created); err != nil {
		return "", err
	}
	if created.ID == "" {
		return "", errors.New("google tasks: the answer has no task ID")
	}
	return created.ID, nil
}

// Update leaves Priority out: Google Tasks has no such field.
func (google) Update(ctx context.Context, listID, id string, c change) error {
	body := map[string]any{}
	for name, value := range map[string]*string{"title": c.Title, "notes": c.Notes, "status": c.Status} {
		if value != nil {
			body[name] = *value
		}
	}
	if c.Due != nil {
		body["due"] = googleDue(*c.Due)
	}
	if c.Status != nil && *c.Status == statusOpen {
		body["completed"] = nil
	}
	if len(body) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, googleLimit)
	defer cancel()
	token, err := googleAccessToken(ctx)
	if err != nil {
		return err
	}
	return googleCall(ctx, token, http.MethodPatch, googleTaskPath(listID, id), nil, body, nil)
}

func (google) Move(context.Context, string, string, string) (string, error) {
	return "", errors.New("google tasks: moving a task to another list isn't supported")
}

func (google) Delete(ctx context.Context, listID, id string) error {
	ctx, cancel := context.WithTimeout(ctx, googleLimit)
	defer cancel()
	token, err := googleAccessToken(ctx)
	if err != nil {
		return err
	}
	return googleCall(ctx, token, http.MethodDelete, googleTaskPath(listID, id), nil, nil, nil)
}

func (google) Login(ctx context.Context) error { return googleLogin(ctx) }

// googleAccessToken trades the stored sign-in for an access token.
func googleAccessToken(ctx context.Context) (string, error) {
	client, err := googleClient(ctx)
	if err != nil {
		return "", googleKeychainError(ctx, err)
	}
	refresh, err := googleRefreshToken(ctx)
	if err != nil {
		return "", googleKeychainError(ctx, err)
	}
	status, answer, err := postToken(ctx, url.Values{
		"client_id":     {client.ClientID},
		"client_secret": {client.ClientSecret},
		"refresh_token": {refresh},
		"grant_type":    {"refresh_token"},
	})
	switch {
	case err != nil:
		return "", fmt.Errorf("google tasks: the token request failed: %w", err)
	case status == http.StatusBadRequest || status == http.StatusUnauthorized:
		return "", errSignInExpired
	case status != http.StatusOK:
		return "", fmt.Errorf("google tasks: the token request failed with HTTP %d", status)
	case answer.AccessToken == "":
		return "", errors.New("google tasks: the token endpoint sent no access token")
	}
	return answer.AccessToken, nil
}

// googleKeychainError is the context's error when it ended, since a Keychain
// read that was stopped looks like a missing entry.
func googleKeychainError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return fmt.Errorf("google tasks: %w", ctx.Err())
	}
	return err
}

// googlePaged gives the items of every page of a list.
func googlePaged[T any](ctx context.Context, token, path string, query url.Values) ([]T, error) {
	var items []T
	for {
		var page struct {
			Items         []T    `json:"items"`
			NextPageToken string `json:"nextPageToken"`
		}
		if err := googleCall(ctx, token, http.MethodGet, path, query, nil, &page); err != nil {
			return nil, err
		}
		items = append(items, page.Items...)
		if page.NextPageToken == "" {
			return items, nil
		}
		query.Set("pageToken", page.NextPageToken)
	}
}

// googleCall sends a request to the API, with payload as JSON unless it is
// nil, and reads the answer into out unless that is nil.
func googleCall(ctx context.Context, token, method, path string, query url.Values, payload, out any) error {
	if googleAPI == realGoogleAPI {
		if err := realInTest("the Google Tasks API"); err != nil {
			return err
		}
	}
	address := googleAPI + path
	if len(query) > 0 {
		address += "?" + query.Encode()
	}
	var body io.Reader
	if payload != nil {
		data, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, address, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("google tasks: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return fmt.Errorf("google tasks: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return googleError(resp.StatusCode, data, token)
	}
	if out == nil {
		return nil
	}
	// An empty answer would read as an empty page, which drops reports and moves.
	if len(bytes.TrimSpace(data)) == 0 || json.Unmarshal(data, out) != nil {
		return errors.New("google tasks: the answer is unreadable")
	}
	return nil
}

// googleError keeps only Google's message from an error answer: a page may
// repeat the request with its token. The token is cut from the message too.
func googleError(status int, body []byte, token string) error {
	var answer struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &answer)
	message := strings.Join(strings.Fields(answer.Error.Message), " ")
	if token != "" {
		message = strings.ReplaceAll(message, token, "[token]")
	}
	err := fmt.Errorf("google tasks answered HTTP %d", status)
	if message != "" {
		err = fmt.Errorf("google tasks answered HTTP %d: %s", status, message)
	}
	// A 5xx answer may come after Google did the change.
	if status >= 400 && status <= 499 {
		return refused{err}
	}
	return err
}

func googleTaskPath(listID, id string) string {
	path := "/lists/" + url.PathEscape(listID) + "/tasks"
	if id != "" {
		path += "/" + url.PathEscape(id)
	}
	return path
}

// googleDue is the API's form of a day; "" clears the due day.
func googleDue(day string) any {
	if day == "" {
		return nil
	}
	return day + "T00:00:00.000Z"
}

// googleLocalDay is the local day of an RFC 3339 time, or "".
func googleLocalDay(stamp string) string {
	t, err := time.Parse(time.RFC3339, stamp)
	if err != nil {
		return ""
	}
	return t.Local().Format(dateLayout)
}

func (g googleTask) task() task {
	status := g.Status
	if status == "" {
		status = statusOpen
	}
	return task{
		ID: g.ID, Title: g.Title, Due: g.Due[:min(len(g.Due), len(dateLayout))], Notes: g.Notes,
		Parent: g.Parent, Status: status,
	}
}
