package cli

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/zalando/go-keyring"

	"github.com/haturatu/sketchfab-cli/internal/api"
	"github.com/haturatu/sketchfab-cli/internal/auth"
	"github.com/haturatu/sketchfab-cli/internal/config"
	"github.com/haturatu/sketchfab-cli/internal/logging"
)

const (
	uidA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	uidB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

// env is an isolated installation talking to a fake API.
type env struct {
	t   *testing.T
	url string
	mux *http.ServeMux
	tty bool
	// open replaces the browser.
	open func(string) error
}

type result struct {
	code     int
	out, err string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	keyring.MockInit()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("SKETCHFAB_API_TOKEN", "secret")
	t.Setenv("SKETCHFAB_ACCESS_TOKEN", "")
	t.Chdir(t.TempDir())
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &env{t: t, url: srv.URL, mux: mux}
}

func (e *env) handle(pattern string, h http.HandlerFunc) {
	method, path, _ := strings.Cut(pattern, " ")
	e.mux.HandleFunc(method+" /v3"+path, h)
}

func (e *env) json(pattern, body string) {
	e.handle(pattern, func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, body) })
}

func (e *env) runIn(stdin string, args ...string) result {
	e.t.Helper()
	var out, errOut bytes.Buffer
	a := &app{
		in: strings.NewReader(stdin), out: &out, err: &errOut,
		inTTY: e.tty, errTTY: e.tty,
		cfg:     config.Default(),
		log:     &logging.Logger{Out: &out, Err: &errOut},
		baseURL: e.url + "/v3", oauthURL: e.url + "/oauth2", pollInterval: time.Millisecond,
		openURL: func(u string) error { fmt.Fprintln(&out, "open", u); return nil },
	}
	if e.open != nil {
		a.openURL = e.open
	}
	code := a.run(context.Background(), args)
	return result{code, out.String(), errOut.String()}
}

func (e *env) run(args ...string) result {
	e.t.Helper()
	return e.runIn("", args...)
}

func (e *env) ok(args ...string) string {
	e.t.Helper()
	r := e.run(args...)
	if r.code != 0 {
		e.t.Fatalf("sf %v: exit %d: %s", args, r.code, r.err)
	}
	return r.out
}

func TestLoginSwitchLogout(t *testing.T) {
	e := newEnv(t)
	t.Setenv("SKETCHFAB_API_TOKEN", "")
	e.handle("GET /me", func(w http.ResponseWriter, r *http.Request) {
		name := map[string]string{"Token t1": "alice", "Token t2": "bob", "Bearer t3": "carol"}[r.Header.Get("Authorization")]
		if name == "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		fmt.Fprintf(w, `{"username":%q,"apiToken":"leak"}`, name)
	})
	if r := e.run("user", "me"); r.code != exitAuth {
		t.Errorf("logged out: exit %d", r.code)
	}
	if r := e.runIn("bad\n", "auth", "login", "--with-token"); r.code != exitAuth {
		t.Errorf("bad token: exit %d", r.code)
	}
	for _, token := range []string{"t1\n", "t2\n"} {
		if r := e.runIn(token, "auth", "login", "--with-token"); r.code != 0 || strings.Contains(r.out+r.err, strings.TrimSpace(token)+" ") {
			t.Fatalf("login: %+v", r)
		}
	}
	if out := e.ok("auth", "token"); out != "t2\n" {
		t.Errorf("token = %q", out)
	}
	e.ok("auth", "switch")
	if out := e.ok("auth", "token"); out != "t1\n" {
		t.Errorf("token after switch = %q", out)
	}
	if out := e.ok("user", "me", "--json", "*"); strings.Contains(out, "leak") {
		t.Errorf("user me printed the token: %s", out)
	}
	if out := e.ok("auth", "status"); !strings.Contains(out, "alice\tyes\tkeyring\tok") || !strings.Contains(out, "bob\tno") {
		t.Errorf("status = %q", out)
	}
	e.ok("auth", "logout")
	if out := e.ok("auth", "token"); out != "t2\n" {
		t.Errorf("token after logout = %q", out)
	}
	if r := e.runIn("t3", "auth", "login", "--with-token", "--oauth"); r.code != 0 {
		t.Errorf("oauth login: %+v", r)
	}
	e.ok("user", "me")
}

// serveOAuth fakes the OAuth server. Each token request yields token N.
func (e *env) serveOAuth(expiresIn int) *[]url.Values {
	requests := &[]url.Values{}
	e.mux.HandleFunc("GET /oauth2/authorize/", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("response_type") != "code" || q.Get("client_id") != "id" {
			e.t.Errorf("authorize query = %v", q)
		}
		back := q.Get("redirect_uri") + "?code=c0de&state=" + url.QueryEscape(q.Get("state"))
		http.Redirect(w, r, back, http.StatusFound)
	})
	e.mux.HandleFunc("POST /oauth2/token/", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		*requests = append(*requests, r.PostForm)
		if r.PostForm.Get("client_secret") != "shh" {
			w.WriteHeader(http.StatusUnauthorized)
			io.WriteString(w, `{"error":"invalid_client"}`)
			return
		}
		n := len(*requests)
		fmt.Fprintf(w, `{"access_token":"a%d","token_type":"Bearer","expires_in":%d,"refresh_token":"r%d"}`, n, expiresIn, n)
	})
	e.handle("GET /me", func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer a") {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		io.WriteString(w, `{"username":"alice"}`)
	})
	e.open = func(link string) error {
		resp, err := http.Get(link)
		if err == nil {
			resp.Body.Close()
		}
		return err
	}
	return requests
}

// freeRedirect returns a loopback URI on an unused port.
func freeRedirect(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return "http://" + l.Addr().String() + "/callback"
}

func TestWebLoginAndRefresh(t *testing.T) {
	e := newEnv(t)
	t.Setenv("SKETCHFAB_API_TOKEN", "")
	t.Setenv("SKETCHFAB_CLIENT_ID", "")
	t.Setenv("SKETCHFAB_CLIENT_SECRET", "")
	requests := e.serveOAuth(2592000)
	redirect := freeRedirect(t)

	if r := e.run("auth", "login", "--web"); r.code != exitError || !strings.Contains(r.err, "client ID") {
		t.Errorf("no client ID: %+v", r)
	}
	login := []string{"auth", "login", "--web", "--client-id", "id", "--redirect-uri", redirect}
	if r := e.run(login...); r.code != exitError || !strings.Contains(r.err, "SKETCHFAB_CLIENT_SECRET") {
		t.Errorf("no secret: %+v", r)
	}
	t.Setenv("SKETCHFAB_CLIENT_SECRET", "wrong")
	if r := e.run(login...); r.code != exitError || !strings.Contains(r.err, "invalid_client") || strings.Contains(r.err, "wrong") {
		t.Errorf("wrong secret: %+v", r)
	}
	t.Setenv("SKETCHFAB_CLIENT_SECRET", "shh")
	e.ok(login...)
	got := (*requests)[1]
	if got.Get("grant_type") != "authorization_code" || got.Get("code") != "c0de" || got.Get("redirect_uri") != redirect {
		t.Errorf("token request = %v", got)
	}

	// The client ID, redirect URI and secret are remembered.
	t.Setenv("SKETCHFAB_CLIENT_SECRET", "")
	e.ok("auth", "login", "--web")
	if out := e.ok("auth", "status"); !strings.Contains(out, "ok, expires 20") {
		t.Errorf("status = %q", out)
	}
	e.ok("auth", "refresh")
	got = (*requests)[3]
	if got.Get("grant_type") != "refresh_token" || got.Get("refresh_token") != "r3" || got.Get("client_id") != "id" {
		t.Errorf("refresh request = %v", got)
	}
	if out := e.ok("auth", "token"); out != "a4\n" || len(*requests) != 4 {
		t.Errorf("token = %q after %d requests", out, len(*requests))
	}
}

func TestAutomaticRenewal(t *testing.T) {
	e := newEnv(t)
	t.Setenv("SKETCHFAB_API_TOKEN", "")
	requests := e.serveOAuth(2592000)
	cfg := config.Default()
	cfg.AddUser("alice")
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	store := func(secret string, expires int64) {
		t.Helper()
		if err := auth.SaveKeyring("alice", api.Credential{
			Token: "a0", Scheme: "Bearer", RefreshToken: "r0", ClientID: "id", ClientSecret: secret,
			RenewAt: now - 1, ExpiresAt: expires,
		}); err != nil {
			t.Fatal(err)
		}
	}
	store("shh", now+1000)
	for range 2 {
		if out := e.ok("auth", "token"); out != "a1\n" {
			t.Errorf("token = %q", out)
		}
	}
	if len(*requests) != 1 {
		t.Errorf("%d token requests, want 1", len(*requests))
	}
	// A failed renewal is not fatal while the old token still works.
	store("wrong", now+1000)
	if r := e.run("auth", "token"); r.out != "a0\n" || !strings.Contains(r.err, "warning: cannot renew") {
		t.Errorf("failed renewal: %+v", r)
	}
	store("shh", now-1)
	if r := e.run("user", "me"); r.code != exitAuth || !strings.Contains(r.err, "expired") {
		t.Errorf("expired: %+v", r)
	}
}

func TestModelList(t *testing.T) {
	e := newEnv(t)
	e.json("GET /me/models", `{"next":null,"results":[
		{"uid":"1","name":"Teto","publishedAt":"2026-01-02T00:00:00","createdAt":"2026-01-01T00:00:00"},
		{"uid":"2","name":"Body","publishedAt":null},
		{"uid":"3","name":"Hand","status":{"processing":"PROCESSING"}}]}`)
	want := "1\tTeto\tPUBLISHED\t2026-01-01\n2\tBody\tDRAFT\t\n3\tHand\tPROCESSING\t\n"
	if out := e.ok("model", "list"); out != want {
		t.Errorf("got %q", out)
	}
	if out := e.ok("model", "list", "--json", "uid,name", "--jq", ".[0].name"); out != "Teto\n" {
		t.Errorf("got %q", out)
	}
	e.ok("config", "set", "output", "json")
	if out := e.ok("model", "list"); !json.Valid([]byte(out)) {
		t.Errorf("got %q", out)
	}
}

func TestSearchFlagsReachTheAPI(t *testing.T) {
	e := newEnv(t)
	var query string
	e.handle("GET /search", func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.RawQuery
		io.WriteString(w, `{"results":[]}`)
	})
	e.ok("search", "models", "human", "hand", "--downloadable", "--license", "cc0", "--max-faces", "5000", "--tag", "a,b", "--sort", "-likeCount", "-L", "5")
	want := "count=5&downloadable=true&license=cc0&max_face_count=5000&q=human+hand&sort_by=-likeCount&tags=a&tags=b&type=models"
	if query != want {
		t.Errorf("query = %s", query)
	}
}

func TestUpload(t *testing.T) {
	e := newEnv(t)
	if err := os.WriteFile("model.glb", []byte("glTF"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("README.md", []byte("about"), 0o644); err != nil {
		t.Fatal(err)
	}
	var form map[string][]string
	var fileName string
	e.handle("POST /models", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Error(err)
		}
		form = r.MultipartForm.Value
		fileName = r.MultipartForm.File["modelFile"][0].Filename
		w.WriteHeader(http.StatusCreated)
		fmt.Fprintf(w, `{"uid":%q}`, uidA)
	})
	e.json("GET /models/"+uidA, `{"uid":"`+uidA+`","viewerUrl":"https://sketchfab.com/x","status":{"processing":"SUCCEEDED"}}`)

	out := e.ok("model", "upload", "model.glb", "--description-file", "README.md", "--tag", "x,y", "--license", "cc0")
	if out != "https://sketchfab.com/3d-models/"+uidA+"\n" {
		t.Errorf("out = %q", out)
	}
	got := fmt.Sprint(form["name"], form["description"], form["tags"], form["isPublished"], form["isInspectable"], fileName)
	if want := "[model] [about] [x y] [false] [true]model.glb"; got != want {
		t.Errorf("form = %s", got)
	}

	r := e.run("model", "upload", "model.glb", "--publish", "--wait", "--json", "uid,viewerUrl")
	if r.out != `{"uid":"`+uidA+`","viewerUrl":"https://sketchfab.com/x"}`+"\n" || !strings.Contains(r.err, "SUCCEEDED") {
		t.Errorf("result = %+v", r)
	}
	if form["isPublished"][0] != "true" {
		t.Error("--publish was ignored")
	}

	if err := os.WriteFile("model.pmx", []byte("Pmx"), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := e.run("model", "upload", "model.pmx"); r.code != exitError || !strings.Contains(r.err, "GLB") {
		t.Errorf("pmx: %+v", r)
	}
}

func TestZipDir(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"scene.gltf", "textures/a.png", ".git/config", ".env"} {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	f, err := zipDir(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	r, err := zip.NewReader(f, f.size)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range r.File {
		names = append(names, entry.Name)
	}
	if got := strings.Join(names, " "); got != "scene.gltf textures/a.png" {
		t.Errorf("entries = %s", got)
	}
	f.close()
	if _, err := os.Stat(f.Name()); !os.IsNotExist(err) {
		t.Error("temporary archive was not removed")
	}
	if _, err := zipDir(context.Background(), t.TempDir()); err == nil {
		t.Error("empty directory accepted")
	}
}

func makeZip(t *testing.T, names ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, n := range names {
		f, err := w.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		io.WriteString(f, n)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// serveModel registers a downloadable model and counts archive transfers.
func (e *env) serveModel(uid, name string, archives map[string][]byte) *int {
	transfers := new(int)
	links := map[string]any{}
	for format, data := range archives {
		path := "/files/" + uid + "." + format
		links[format] = map[string]any{"url": e.url + path, "size": len(data), "expires": 300}
		e.mux.HandleFunc("GET "+path, func(w http.ResponseWriter, _ *http.Request) {
			*transfers++
			w.Write(data)
		})
	}
	body, _ := json.Marshal(links)
	e.json("GET /models/"+uid+"/download", string(body))
	e.json("GET /models/"+uid, fmt.Sprintf(`{"uid":%q,"name":%q,"updatedAt":"2026-01-01","viewerUrl":"https://sketchfab.com/m",
		"user":{"username":"alice","displayName":"Alice","profileUrl":"https://sketchfab.com/alice"},
		"license":{"slug":"by","fullName":"Creative Commons Attribution","url":"http://cc/by"}}`, uid, name))
	return transfers
}

func TestDownload(t *testing.T) {
	e := newEnv(t)
	e.serveModel(uidA, "椅子 / Chair!", map[string][]byte{"glb": []byte("glb-a"), "gltf": makeZip(t, "scene.gltf", "textures/a.png")})
	e.serveModel(uidB, "../..", map[string][]byte{"glb": []byte("glb-b")})

	if out := e.ok("model", "download", uidA); out != "椅子-chair-aaaaaaaa.glb\n" {
		t.Errorf("out = %q", out)
	}
	if data, _ := os.ReadFile("椅子-chair-aaaaaaaa.glb"); string(data) != "glb-a" {
		t.Errorf("content = %q", data)
	}
	meta, err := os.ReadFile("椅子-chair-aaaaaaaa.metadata.json")
	if err != nil || !strings.Contains(string(meta), "by Alice (https://sketchfab.com/alice) is licensed under Creative Commons Attribution (http://cc/by)") {
		t.Errorf("metadata = %s, %v", meta, err)
	}
	if r := e.run("model", "download", uidA); r.code != exitError || !strings.Contains(r.err, "--force") {
		t.Errorf("existing file: %+v", r)
	}
	e.ok("model", "download", uidA, "--force")
	if out := e.ok("model", "download", uidA, "-o", "-"); out != "glb-a" {
		t.Errorf("stdout = %q", out)
	}
	if out := e.ok("model", "download", uidA, "-o", "sub/x.glb", "--no-metadata"); out != filepath.Join("sub", "x.glb")+"\n" {
		t.Errorf("out = %q", out)
	}

	for range 2 {
		out := e.ok("model", "download", uidA, "--format", "gltf", "-o", "assets/", "--force")
		if want := filepath.Join("assets", "椅子-chair-aaaaaaaa"); out != want+"\n" {
			t.Errorf("out = %q", out)
		}
		if _, err := os.Stat(filepath.Join("assets", "椅子-chair-aaaaaaaa", "textures", "a.png")); err != nil {
			t.Error(err)
		}
	}
	entries, _ := os.ReadDir("assets")
	if len(entries) != 2 {
		t.Errorf("leftover files in assets: %v", entries)
	}

	// One missing format must not hide the successful download.
	r := e.run("model", "download", uidA, uidB, "--format", "gltf", "-o", "many")
	if r.code != exitError || !strings.Contains(r.out, "aaaaaaaa") || !strings.Contains(r.err, "available: glb") {
		t.Errorf("partial failure: %+v", r)
	}
	if out := e.ok("model", "download", uidB); out != "model-bbbbbbbb.glb\n" {
		t.Errorf("out = %q", out)
	}
}

func TestDownloadCache(t *testing.T) {
	e := newEnv(t)
	transfers := e.serveModel(uidA, "a", map[string][]byte{"glb": []byte("x")})
	for range 2 {
		e.ok("model", "download", uidA, "--cache", "--force")
	}
	if *transfers != 1 {
		t.Errorf("transfers = %d", *transfers)
	}
	e.ok("cache", "clear")
	e.ok("model", "download", uidA, "--cache", "--force")
	if *transfers != 2 {
		t.Errorf("transfers after clear = %d", *transfers)
	}
}

func TestUnsafeArchiveIsRejected(t *testing.T) {
	e := newEnv(t)
	e.serveModel(uidA, "a", map[string][]byte{"gltf": makeZip(t, "../../evil")})
	r := e.run("model", "download", uidA, "--format", "gltf", "-o", "d/")
	if r.code != exitError || !strings.Contains(r.err, "unsafe path") {
		t.Errorf("result = %+v", r)
	}
	if entries, _ := os.ReadDir("d"); len(entries) != 0 {
		t.Errorf("leftovers: %v", entries)
	}
}

func TestDeleteConfirmation(t *testing.T) {
	e := newEnv(t)
	deleted := 0
	e.handle("DELETE /models/"+uidA, func(w http.ResponseWriter, _ *http.Request) {
		deleted++
		w.WriteHeader(http.StatusNoContent)
	})
	if r := e.run("model", "delete", uidA); r.code != exitError || deleted != 0 {
		t.Errorf("no terminal: %+v", r)
	}
	e.tty = true
	if r := e.runIn("n\n", "model", "delete", uidA); r.code != exitCancel || deleted != 0 {
		t.Errorf("declined: %+v", r)
	}
	if r := e.runIn("y\n", "model", "delete", uidA); r.code != exitOK || deleted != 1 {
		t.Errorf("accepted: %+v", r)
	}
	e.tty = false
	e.ok("model", "delete", uidA, "--yes")
	if deleted != 2 {
		t.Errorf("deleted = %d", deleted)
	}
}

func TestEditSendsOnlyChangedFields(t *testing.T) {
	e := newEnv(t)
	var form map[string][]string
	e.handle("PATCH /models/"+uidA, func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Error(err)
		}
		form = r.MultipartForm.Value
		w.WriteHeader(http.StatusNoContent)
	})
	if r := e.run("model", "edit", uidA); r.code != exitError {
		t.Errorf("empty edit: %+v", r)
	}
	e.ok("model", "edit", uidA, "--name", "New", "--private=false", "--comments=false")
	if got := fmt.Sprint(form); got != "map[hasCommentsDisabled:[true] name:[New] private:[false]]" {
		t.Errorf("form = %s", got)
	}
	e.ok("model", "publish", uidA)
	if got := fmt.Sprint(form); got != "map[isPublished:[true]]" {
		t.Errorf("form = %s", got)
	}
}

func TestCollections(t *testing.T) {
	e := newEnv(t)
	var got []string
	record := func(status int, body string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			_ = r.ParseMultipartForm(1 << 20)
			got = append(got, fmt.Sprintf("%s %v", r.Method, r.Form))
			w.WriteHeader(status)
			io.WriteString(w, body)
		}
	}
	e.handle("POST /collections", record(201, `{"uid":"`+uidB+`"}`))
	e.json("GET /collections/"+uidB, `{"uid":"`+uidB+`","name":"Old"}`)
	e.handle("PATCH /collections/"+uidB, record(204, ""))
	e.handle("DELETE /collections/"+uidB, record(204, ""))
	e.handle("POST /collections/"+uidB+"/models", record(201, ""))
	e.handle("DELETE /collections/"+uidB+"/models", record(204, ""))

	if out := e.ok("collection", "create", "Chairs", uidA); out != uidB+"\n" {
		t.Errorf("out = %q", out)
	}
	e.ok("collection", "edit", uidB, "-d", "text")
	e.ok("collection", "add", uidB, uidA)
	e.ok("collection", "remove", uidB, uidA)
	e.ok("collection", "delete", uidB, "--yes")
	want := []string{
		"POST map[description:[] models:[" + uidA + "] name:[Chairs]]",
		"PATCH map[description:[text] name:[Old]]",
		"POST map[models:[" + uidA + "]]",
		"DELETE map[models:[" + uidA + "]]",
		"DELETE map[]",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got\n%s", strings.Join(got, "\n"))
	}
}

func TestAPICommand(t *testing.T) {
	e := newEnv(t)
	e.json("GET /me", `{"username":"alice"}`)
	e.handle("POST /echo", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
			_ = r.ParseMultipartForm(1 << 20)
			_ = json.NewEncoder(w).Encode(map[string]any{"form": r.MultipartForm.Value, "files": len(r.MultipartForm.File)})
			return
		}
		io.Copy(w, r.Body)
	})
	e.handle("GET /bad", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(400)
		io.WriteString(w, `{"detail":"no"}`)
	})
	if out := e.ok("api", "/me", "--jq", ".username"); out != "alice\n" {
		t.Errorf("out = %q", out)
	}
	if out := e.ok("api", "/echo", "-f", "a=1", "-f", "a=x=2"); out != `{"files":0,"form":{"a":["1","x=2"]}}`+"\n" {
		t.Errorf("out = %q", out)
	}
	if err := os.WriteFile("f.bin", []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out := e.ok("api", "/echo", "-f", "a=1", "-f", "file=@f.bin"); out != `{"files":1,"form":{"a":["1"]}}`+"\n" {
		t.Errorf("out = %q", out)
	}
	if r := e.runIn(`{"x":1}`, "api", "/echo", "--input", "-"); r.out != `{"x":1}`+"\n" {
		t.Errorf("result = %+v", r)
	}
	if r := e.run("api", "/bad"); r.code != exitError || r.out != `{"detail":"no"}`+"\n" {
		t.Errorf("result = %+v", r)
	}
}

func TestInterruptExitCode(t *testing.T) {
	e := newEnv(t)
	for sig, want := range map[syscall.Signal]int{syscall.SIGINT: exitInterrupt, syscall.SIGTERM: exitTerminate} {
		ctx, cancel := context.WithCancelCause(context.Background())
		cancel(signalError{sig})
		a := newApp()
		a.out, a.err, a.baseURL = io.Discard, io.Discard, e.url+"/v3"
		a.log = &logging.Logger{Out: io.Discard, Err: io.Discard}
		if code := a.run(ctx, []string{"user", "me"}); code != want {
			t.Errorf("%v: exit %d", sig, code)
		}
	}
}

func TestSlug(t *testing.T) {
	for in, want := range map[string]string{
		"Hello,  World!":        "hello-world",
		"../../etc/passwd":      "etc-passwd",
		"!!!":                   "model",
		"重音テト":                  "重音テト",
		strings.Repeat("a", 90): strings.Repeat("a", 60),
	} {
		if got := slug(in); got != want {
			t.Errorf("slug(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestURLExt(t *testing.T) {
	for in, want := range map[string]string{
		"https://h/a/model.ZIP?sig=x.y": ".zip",
		"https://h/a/model.blend":       ".blend",
		"https://h/a/model":             ".zip",
		"https://h/a.%2Fx":              ".zip",
	} {
		if got := urlExt(in); got != want {
			t.Errorf("urlExt(%q) = %q, want %q", in, got, want)
		}
	}
}
