package cli

import (
	"net/http"
	"os"
	"strings"
	"testing"
)

const org = "/orgs/@team"

// fails checks that each command line is rejected before any request.
func (e *env) fails(lines ...[]string) {
	e.t.Helper()
	for _, args := range lines {
		if r := e.run(args...); r.code != exitError {
			e.t.Errorf("sf %v: %+v", args, r)
		}
	}
}

func TestSocial(t *testing.T) {
	e := newEnv(t)
	e.json("GET /users/@alice", `{"username":"alice","uid":"u1"}`)
	log := e.record(201, `{"uid":"new"}`, "POST /me/likes", "POST /me/subscriptions", "POST /me/followings", "POST /comments")
	e.ok("model", "like", uidA, uidB)
	e.ok("collection", "subscribe", uidA)
	e.ok("user", "follow", "alice", uidB)
	if out := e.ok("comment", "create", uidA, "--body", "Nice"); out != "new\n" {
		t.Errorf("out = %q", out)
	}
	e.expect(log, "POST /me/likes map[model:["+uidA+"]]", "POST /me/likes map[model:["+uidB+"]]",
		"POST /me/subscriptions map[collection:["+uidA+"]]",
		"POST /me/followings map[toUser:[u1]]", "POST /me/followings map[toUser:["+uidB+"]]",
		"POST /comments map[body:[Nice] model:["+uidA+"]]")

	del := e.record(204, "", "DELETE /me/likes/"+uidA, "DELETE /me/subscriptions/"+uidA, "DELETE /me/followings/u1", "DELETE /comments/c1")
	e.ok("model", "unlike", uidA)
	e.ok("collection", "unsubscribe", uidA)
	e.ok("user", "unfollow", "alice")
	e.fails([]string{"comment", "delete", "c1"}) // no confirmation
	e.ok("comment", "delete", "c1", "--yes")
	e.expect(del, "DELETE /me/likes/"+uidA+" map[]", "DELETE /me/subscriptions/"+uidA+" map[]",
		"DELETE /me/followings/u1 map[]", "DELETE /comments/c1 map[]")
	e.fails([]string{"model", "like", uidA, "bad"}, []string{"user", "follow", uidA, "nobody"},
		[]string{"comment", "create", uidA}, []string{"comment", "create", uidA, "--body", " "},
		[]string{"comment", "list"}, []string{"comment", "delete", "../x", "--yes"})
	e.expect(log)
}

func TestListSources(t *testing.T) {
	e := newEnv(t)
	log := e.record(200, `{"results":[]}`, "GET /me/likes", "GET /me/models", "GET /me/models/purchases", "GET /me/search", "GET /models",
		"GET /search", "GET "+org+"/models", "GET "+org+"/search", "GET /collections", "GET /me/subscriptions",
		"GET /me/followers", "GET /me/followings", "GET /users/"+uidA+"/followers", "GET /users", "GET /comments",
		"GET /categories", "GET "+org+"/tags", "GET "+org+"/projects", "GET /me/orgs")
	for _, c := range []struct{ args, want string }{
		{"model list", "/me/models map[count:[24]]"},
		{"model list --sort viewCount", "/me/search map[count:[24] sort_by:[viewCount] type:[models]]"},
		{"model list --liked --sort -likedAt", "/me/likes map[count:[24] sort_by:[-likedAt]]"},
		{"model list --liked-by @bob", "/models map[count:[24] liked_by:[bob]]"},
		{"model list --purchased -q tree", "/me/models/purchases map[count:[24] q:[tree]]"},
		{"model list --public --since 2026-01-01", "/models map[count:[24] published_since:[2026-01-01]]"},
		{"model list --user bob -q tree", "/search map[count:[24] q:[tree] type:[models] user:[bob]]"},
		{"model list --org team --user bob --project p1,p2", org + "/models map[count:[24] projects:[p1 p2] users:[bob]]"},
		{"search models --org team chair --tag a --download-type org", org + "/search map[count:[24] downloadable:[org] orgTags:[a] q:[chair] type:[models]]"},
		{"search models --mine --processing failed", "/me/search map[count:[24] processing_status:[failed] type:[models]]"},
		{"search models --archive-max-faces 5", "/search map[archives_max_face_count:[5] count:[24] type:[models]]"},
		{"collection list --public --since 2026-01-01", "/collections map[count:[24] created_since:[2026-01-01]]"},
		{"collection list --subscribed", "/me/subscriptions map[count:[24]]"},
		{"user followers", "/me/followers map[count:[24]]"},
		{"user following --sort -dateJoined", "/me/followings map[count:[24] sort_by:[-dateJoined]]"},
		{"user followers " + uidA, "/users/" + uidA + "/followers map[count:[24]]"},
		{"user list --account pro", "/users map[account:[pro] count:[24]]"},
		{"comment list " + uidA + " --user bob", "/comments map[count:[24] model:[" + uidA + "] user:[bob]]"},
		{"category list --sort -slug", "/categories map[count:[24] sort_by:[-slug]]"},
		{"org list", "/me/orgs map[count:[24]]"},
		{"org tags https://sketchfab.com/orgs/team", org + "/tags map[count:[24]]"},
		{"org project list @team --sort name", org + "/projects map[count:[24] sort_by:[name]]"},
		{"org project list team --parent p1", org + "/search map[count:[24] parent:[p1] type:[projects]]"},
	} {
		e.ok(strings.Fields(c.args)...)
		e.expect(log, "GET "+c.want)
	}
	for _, bad := range []string{
		"model list --since 2026-01-01", "model list --visibility org", "model list --liked --public",
		"model list --org ../me", "model list --org team --since 2026-01-01",
		"search models --org team --license by", "search models --org team --pbr specular", "search models --visibility org",
		"search models --processing failed", "search models --mine --user bob", "search models --mine --org team",
		"collection list --sort createdAt", "user followers " + uidA + " --sort dateJoined", "org tags a/b",
	} {
		e.fails(strings.Fields(bad))
	}
	e.expect(log)
	// Everything about organizations needs a login; public lists do not.
	t.Setenv("SKETCHFAB_API_TOKEN", "")
	e.ok("model", "list", "--public")
	*log = nil
	for _, args := range []string{"model list --org team", "model list --liked", "org list", "org tags team", "user following", "search models --mine"} {
		if r := e.run(strings.Fields(args)...); r.code != exitAuth {
			t.Errorf("%s: %+v", args, r)
		}
	}
	e.expect(log)
}

func TestOrgModels(t *testing.T) {
	e := newEnv(t)
	if err := os.WriteFile("m.glb", []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	a, b := org+"/models/"+uidA, org+"/models/"+uidB
	log := e.record(201, `{"results":[{"uid":"`+uidA+`","viewerUrl":"https://sketchfab.com/orgs/team/x"}]}`,
		"POST "+org+"/models", "PUT "+a, "PUT "+b, "PATCH "+a, "PATCH "+a+"/options", "DELETE "+a)
	e.json("GET "+a, `{"results":[{"uid":"`+uidA+`","name":"Chair","visibility":"private","processingStatus":"SUCCEEDED","isDownloadable":true}]}`)
	e.json("GET "+b, `{"uid":"`+uidB+`","visibility":"protected"}`)

	if out := e.ok("model", "upload", "m.glb", "--org", "team", "--project", "p1", "--shading", "lit", "--background-color", "#000000", "--wait", "--json", "name", "--jq", ".name"); !strings.Contains(out, "Chair") {
		t.Errorf("out = %q", out)
	}
	e.expect(log, "POST "+org+`/models map[name:[m] options:[{"background":{"color":"#000000"},"shading":"lit"}] orgProject:[p1] source:[sf-cli]] modelFile=m.glb`)
	if out := e.ok("model", "status", uidA, "--org", "team"); out != "SUCCEEDED\n" {
		t.Errorf("out = %q", out)
	}
	if out := e.ok("model", "view", uidA, "--org", "team"); !strings.Contains(out, "status\tPRIVATE") {
		t.Errorf("out = %q", out)
	}
	e.ok("model", "edit", uidA, "--org", "team", "--visibility", "public", "--shading", "lit")
	e.expect(log, "PATCH "+a+" map[visibility:[public]]", "PATCH "+a+"/options map[shading:[lit]]")
	if r := e.runIn("pw\n", "model", "edit", uidA, "--org", "team", "--password-file", "-"); r.code != 0 {
		t.Errorf("result = %+v", r)
	}
	e.expect(log, "PATCH "+a+" map[password:[pw] visibility:[protected]]")
	e.ok("model", "replace", uidA, "m.glb", "--org", "team", "--project", "p1", "--yes")
	e.expect(log, "PUT "+a+" map[isInspectable:[true] orgProject:[p1] visibility:[private]] modelFile=m.glb")
	e.ok("model", "delete", uidA, "--org", "team", "--yes")
	e.expect(log, "DELETE "+a+" map[]")

	for _, bad := range []string{
		"upload m.glb --org team", "upload m.glb --org team --project p --publish", "upload m.glb --project p",
		"edit " + uidA + " --visibility org", "edit " + uidA + " --org team --price 3", "edit " + uidA + " --org team --private",
		"replace " + uidA + " m.glb --org team --yes", "replace " + uidB + " m.glb --org team --project p --yes",
	} {
		e.fails(append([]string{"model"}, strings.Fields(bad)...))
	}
	e.expect(log)
}

func TestOrgDownload(t *testing.T) {
	e := newEnv(t)
	e.json("GET "+org+"/models/"+uidA, `{"uid":"`+uidA+`","name":"Chair"}`)
	e.json("GET "+org+"/models/"+uidA+"/download", `{"glb":{"url":"`+e.url+`/files/a.glb","size":4}}`)
	data := "one!"
	e.mux.HandleFunc("GET /files/a.glb", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte(data)) })
	// The response has no updatedAt, so a cached copy must not be trusted.
	for _, data = range []string{"one!", "two!"} {
		e.ok("model", "download", uidA, "--org", "team", "--cache", "--output", "a.glb", "--force")
		if got, _ := os.ReadFile("a.glb"); string(got) != data {
			t.Errorf("got %q, want %q", got, data)
		}
	}
}

func TestOrgManagement(t *testing.T) {
	e := newEnv(t)
	if err := os.WriteFile("a.png", []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	log := e.record(200, `{"uid":"p1","name":"New"}`, "PATCH "+org, "POST "+org+"/projects", "PATCH "+org+"/projects/p1",
		"DELETE "+org+"/projects/p1", "POST "+org+"/matcaps", "PATCH "+org+"/environments/e1", "DELETE "+org+"/backgrounds/b1")
	e.json("GET "+org, `{"results":[{"username":"team","displayName":"Team","orgUrl":"https://sketchfab.com/orgs/team"}]}`)
	e.json("GET "+org+"/projects/p1", `{"uid":"p1","name":"New","modelCount":3}`)
	e.json("GET "+org+"/environments/e1", `{"uid":"e1","name":"Studio"}`)
	for _, c := range []struct{ args, want string }{
		{"org view team", "username\tteam\nname\tTeam\nurl\thttps://sketchfab.com/orgs/team\n"},
		{"org view team --web", "open https://sketchfab.com/orgs/team\n"},
		{"org project view team p1", "name\tNew\nuid\tp1\nmodels\t3\n"},
		{"org project create team New", "p1\n"},
		{"asset view environment e1 --org team", "name\tStudio\nuid\te1\n"},
		{"asset create matcap a.png --org team", "p1\n"},
	} {
		if out := e.ok(strings.Fields(c.args)...); out != c.want {
			t.Errorf("%s: %q", c.args, out)
		}
	}
	e.ok("org", "edit", "team", "--name", "T", "--city", "")
	e.ok("org", "project", "rename", "team", "p1", "New")
	e.ok("org", "project", "delete", "team", "p1", "--yes")
	e.ok("asset", "rename", "environment", "e1", "X", "--org", "team")
	e.ok("asset", "delete", "background", "b1", "--org", "team", "--yes")
	// Names appear twice because they are sent in the query and the form.
	e.expect(log, "POST "+org+"/projects map[name:[New New]]", "POST "+org+"/matcaps map[] image=a.png",
		"PATCH "+org+" map[city:[] displayName:[T]]", "PATCH "+org+"/projects/p1 map[name:[New New]]",
		"DELETE "+org+"/projects/p1 map[]", "PATCH "+org+"/environments/e1 map[name:[X]]", "DELETE "+org+"/backgrounds/b1 map[]")
	e.fails([]string{"org", "edit", "team"}, []string{"org", "project", "delete", "team", "p1"},
		[]string{"org", "project", "view", "team", "../x"}, []string{"org", "project", "rename", "team", "p1", "Ignored"})
}

func TestCatalogAndImages(t *testing.T) {
	e := newEnv(t)
	t.Setenv("SKETCHFAB_API_TOKEN", "")
	e.json("GET /licenses", `{"results":[{"slug":"by","fullName":"CC BY","uri":"https://x/licenses/l1"}]}`)
	e.json("GET /tags/chair", `{"slug":"chair","name":"Chair"}`)
	e.json("GET /collections/thumbnails", `{"`+uidA+`":[{"images":[{"width":64,"height":36,"url":"https://x/t.jpeg"}]}]}`)
	e.json("GET /users/"+uidA, `{"avatar":{"images":[{"width":32,"height":32,"url":"https://x/a.jpeg"}]}}`)
	e.json("GET /comments/c1", `{"uid":"c1","body":"Hi"}`)
	for _, c := range []struct{ args, want string }{
		{"license list", "by\tCC BY\t\t\n"},
		{"license view by", "slug\tby\nname\tCC BY\n"},
		{"license view l1 --jq .slug", "by\n"},
		{"tag view chair", "slug\tchair\nname\tChair\n"},
		{"collection thumbnails " + uidA, "64\t36\thttps://x/t.jpeg\n"},
		{"user avatar " + uidA, "32\t32\thttps://x/a.jpeg\n"},
		{"comment view c1", "uid\tc1\n\nHi\n"},
	} {
		if out := e.ok(strings.Fields(c.args)...); out != c.want {
			t.Errorf("%s: %q", c.args, out)
		}
	}
	e.fails([]string{"license", "view", "nope"}, []string{"tag", "view", "a/b"})
	t.Setenv("SKETCHFAB_API_TOKEN", "secret")
	e.json("GET /me/account", `{"account":"pro","uploadSizeLimit":209715200}`)
	if out := e.ok("user", "account"); out != "account\tpro\nupload size limit\t200.0 MiB\n" {
		t.Errorf("out = %q", out)
	}
}
