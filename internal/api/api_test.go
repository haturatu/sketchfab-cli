package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

const uid = "9aea3b516d3e4e169710049b32282670"

func newTestClient(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c := New(Credential{Token: "secret"}, "sf-cli/test")
	c.BaseURL = srv.URL + "/v3"
	c.RetryDelay = time.Millisecond
	return c
}

func TestParseModelUID(t *testing.T) {
	valid := []string{
		uid,
		strings.ToUpper(uid),
		"https://sketchfab.com/3d-models/the-wizards-chair-" + uid,
		"https://sketchfab.com/3d-models/" + uid + "?utm=1",
		"sketchfab.com/models/" + uid + "/embed",
		"https://api.sketchfab.com/v3/models/" + uid,
	}
	for _, arg := range valid {
		if got, err := ParseModelUID(arg); err != nil || got != uid {
			t.Errorf("ParseModelUID(%q) = %q, %v", arg, got, err)
		}
	}
	invalid := []string{
		"", "../me", uid + "0",
		"https://evil.example/3d-models/" + uid,
		"https://sketchfab.com/someone/collections/x-" + uid,
	}
	for _, arg := range invalid {
		if got, err := ParseModelUID(arg); err == nil {
			t.Errorf("ParseModelUID(%q) = %q, want an error", arg, got)
		}
	}
}

func TestParseOldModelUID(t *testing.T) {
	const old = "tDSFgiTspWz3XiHIrWqtbNIkcLL"
	for _, arg := range []string{old, "https://sketchfab.com/3d-models/upside-down-" + old, "https://sketchfab.com/models/" + old} {
		if got, err := ParseModelUID(arg); err != nil || got != old {
			t.Errorf("ParseModelUID(%q) = %q, %v", arg, got, err)
		}
	}
	for _, arg := range []string{old + "x", "https://evil.example/3d-models/" + old, "https://sketchfab.com/" + old} {
		if got, err := ParseModelUID(arg); err == nil {
			t.Errorf("ParseModelUID(%q) = %q, want an error", arg, got)
		}
	}
}

func TestUserLookup(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"path":%q}`, r.URL.Path)
	})
	for name, want := range map[string]string{"alice": "/users/@alice", uid: "/users/" + uid} {
		got, err := c.User(context.Background(), name)
		if path, _ := got["path"].(string); err != nil || !strings.HasSuffix(path, want) {
			t.Errorf("User(%q) requested %v, %v", name, got, err)
		}
	}
}

func TestOrgPath(t *testing.T) {
	for arg, want := range map[string]string{
		"team": "/orgs/@team", "@my-team": "/orgs/@my-team", uid: "/orgs/" + uid,
		"https://sketchfab.com/orgs/team/projects": "/orgs/@team",
	} {
		if got, err := OrgPath(arg); err != nil || got != want {
			t.Errorf("OrgPath(%q) = %q, %v", arg, got, err)
		}
	}
	for _, arg := range []string{"", "..", "a/b", "a?b", "https://evil.example/orgs/team"} {
		if got, err := OrgPath(arg); err == nil {
			t.Errorf("OrgPath(%q) = %q, want an error", arg, got)
		}
	}
}

func TestParseCollectionUID(t *testing.T) {
	for _, arg := range []string{
		"https://sketchfab.com/someone/collections/chairs-" + uid,
		"https://sketchfab.com/playlists/embed?collection=" + uid,
	} {
		if got, err := ParseCollectionUID(arg); err != nil || got != uid {
			t.Errorf("ParseCollectionUID(%q) = %q, %v", arg, got, err)
		}
	}
}

func TestParseUser(t *testing.T) {
	for _, arg := range []string{"alice", "@alice", "https://sketchfab.com/alice/models"} {
		if got, err := ParseUser(arg); err != nil || got != "alice" {
			t.Errorf("ParseUser(%q) = %q, %v", arg, got, err)
		}
	}
	if _, err := ParseUser("a/b"); err == nil {
		t.Error("ParseUser accepted a slash")
	}
}

func TestResolveURLRejectsOtherHosts(t *testing.T) {
	c := New(Credential{}, "")
	for _, path := range []string{"https://evil.example/v3/me", "http://api.sketchfab.com/v3/me"} {
		if _, err := c.ResolveURL(path, nil); err == nil {
			t.Errorf("ResolveURL(%q) succeeded", path)
		}
	}
	for _, path := range []string{"me", "/me", "v3/me", "/v3/me", DefaultBaseURL + "/me"} {
		if u, err := c.ResolveURL(path, nil); err != nil || u.String() != DefaultBaseURL+"/me" {
			t.Errorf("ResolveURL(%q) = %v, %v", path, u, err)
		}
	}
}

func TestListFollowsPagesUpToLimit(t *testing.T) {
	var requests int
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.Header.Get("Authorization") != "Token secret" {
			t.Errorf("Authorization = %q", r.Header.Get("Authorization"))
		}
		if r.URL.Query().Get("q") != "chair" {
			t.Errorf("query lost: %s", r.URL)
		}
		page := r.URL.Query().Get("cursor")
		next := fmt.Sprintf(`"http://%s/v3/search?q=chair&cursor=%s1"`, r.Host, page)
		if len(page) == 2 {
			next = "null"
		}
		fmt.Fprintf(w, `{"next":%s,"results":[{"uid":"%s-a"},{"uid":"%s-b"}]}`, next, page, page)
	})
	for limit, want := range map[int]int{0: 6, 3: 3, 100: 6} {
		items, err := c.List(context.Background(), "/search", url.Values{"q": {"chair"}}, limit)
		if err != nil || len(items) != want {
			t.Errorf("limit %d: got %d items, %v; want %d", limit, len(items), err, want)
		}
	}
	if requests != 3+2+3 {
		t.Errorf("made %d requests, want 8", requests)
	}
}

func TestOnlyGETIsRetried(t *testing.T) {
	attempts := map[string]int{}
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		attempts[r.Method]++
		if r.Method == http.MethodGet && attempts[r.Method] == 3 {
			io.WriteString(w, `{}`)
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	})
	if _, err := c.Get(context.Background(), "/me", nil, nil); err != nil {
		t.Error(err)
	}
	if _, err := c.Send(context.Background(), http.MethodPost, "/collections", nil); err == nil {
		t.Error("POST succeeded")
	}
	if attempts["GET"] != 3 || attempts["POST"] != 1 {
		t.Errorf("attempts = %v", attempts)
	}
}

func TestRetryAfterLongDelayGivesUp(t *testing.T) {
	attempts := 0
	c := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		attempts++
		w.Header().Set("Retry-After", "3600")
		w.WriteHeader(http.StatusTooManyRequests)
	})
	if _, err := c.Get(context.Background(), "/me", nil, nil); err == nil || attempts != 1 {
		t.Errorf("err = %v after %d attempts", err, attempts)
	}
}

func TestErrorDetails(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/me") {
			w.WriteHeader(http.StatusUnauthorized)
			io.WriteString(w, `{"detail":"Invalid API token"}`)
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"tags":["Too many tags."],"name":["Too long."]}`)
	})
	_, err := c.Me(context.Background())
	if !IsAuth(err) || !strings.Contains(err.Error(), "Invalid API token") {
		t.Errorf("err = %v", err)
	}
	_, err = c.Get(context.Background(), "/x", nil, nil)
	if IsAuth(err) || !strings.HasSuffix(err.Error(), "name: Too long.; tags: Too many tags.") {
		t.Errorf("err = %v", err)
	}
	c.Credential = Credential{}
	if _, err := c.Me(context.Background()); !errors.Is(err, ErrNoCredentials) {
		t.Errorf("err = %v", err)
	}
}

func TestTokenIsNotSentToStorageHost(t *testing.T) {
	storage := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h := r.Header.Get("Authorization"); h != "" {
			t.Errorf("storage host received %q", h)
		}
		io.WriteString(w, "data")
	}))
	defer storage.Close()
	c := New(Credential{Token: "secret"}, "")
	body, size, err := c.Open(context.Background(), storage.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	if size != 4 {
		t.Errorf("size = %d", size)
	}
}

func TestUploadSendsKnownLength(t *testing.T) {
	content := strings.Repeat("x", 1<<20)
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength <= int64(len(content)) || len(r.TransferEncoding) > 0 {
			t.Errorf("ContentLength = %d, TransferEncoding = %v", r.ContentLength, r.TransferEncoding)
		}
		if err := r.ParseMultipartForm(4 << 20); err != nil {
			t.Error(err)
			return
		}
		if got := r.MultipartForm.Value["tags"]; len(got) != 2 {
			t.Errorf("tags = %v", got)
		}
		if r.FormValue("source") != Source {
			t.Errorf("source = %q", r.FormValue("source"))
		}
		f, h, err := r.FormFile("modelFile")
		if err != nil {
			t.Error(err)
			return
		}
		data, _ := io.ReadAll(f)
		if h.Filename != "a.glb" || string(data) != content {
			t.Errorf("file %q with %d bytes", h.Filename, len(data))
		}
		w.WriteHeader(http.StatusCreated)
		fmt.Fprintf(w, `{"uid":%q}`, uid)
	})
	var form Form
	form.Add("tags", "a", "b")
	got, err := c.Upload(context.Background(), form, "a.glb", strings.NewReader(content), int64(len(content)))
	if err != nil || got["uid"] != uid {
		t.Errorf("Upload = %v, %v", got, err)
	}
}

func TestWaitProcessed(t *testing.T) {
	for final, wantErr := range map[string]bool{Succeeded: false, Failed: true} {
		states := []string{Pending, Processing, final}
		i := 0
		c := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
			fmt.Fprintf(w, `{"status":{"processing":%q,"error":"bad mesh"}}`, states[i])
			i++
		})
		var seen []string
		_, err := c.WaitProcessed(context.Background(), uid, time.Millisecond, func(s string) { seen = append(seen, s) })
		if (err != nil) != wantErr || len(seen) != 3 {
			t.Errorf("%s: err = %v, states = %v", final, err, seen)
		}
		if wantErr && !strings.Contains(err.Error(), "bad mesh") {
			t.Errorf("err = %v", err)
		}
	}
}
