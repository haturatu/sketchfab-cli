package cli

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
)

// record logs the method, path, form values and file fields of requests.
func (e *env) record(status int, body string, patterns ...string) *[]string {
	log := &[]string{}
	for _, p := range patterns {
		e.handle(p, func(w http.ResponseWriter, r *http.Request) {
			_ = r.ParseMultipartForm(1 << 20)
			line := fmt.Sprintf("%s %s %v", r.Method, strings.TrimPrefix(r.URL.Path, "/v3"), r.Form)
			if r.MultipartForm != nil {
				for name, files := range r.MultipartForm.File {
					line += " " + name + "=" + files[0].Filename
				}
			}
			*log = append(*log, line)
			w.WriteHeader(status)
			io.WriteString(w, body)
		})
	}
	return log
}

func (e *env) expect(log *[]string, want ...string) {
	e.t.Helper()
	if got := strings.Join(*log, "\n"); got != strings.Join(want, "\n") {
		e.t.Errorf("requests:\n%s\nwant:\n%s", got, strings.Join(want, "\n"))
	}
	*log = nil
}

func TestLicenses(t *testing.T) {
	e := newEnv(t)
	model := "/models/" + uidA
	log := e.record(204, "", "PATCH "+model)
	lookups := 0
	e.handle("GET /licenses", func(w http.ResponseWriter, _ *http.Request) {
		lookups++
		io.WriteString(w, `{"results":[{"slug":"by"},{"slug":"brand-new"}]}`)
	})
	e.ok("model", "edit", uidA, "--license", "free-st")
	e.expect(log, "PATCH "+model+" map[isInspectable:[true] license:[free-st]]")
	if lookups != 0 {
		t.Error("a known license was looked up")
	}
	// Licenses added after this release work without an update.
	e.ok("model", "edit", uidA, "--license", "brand-new")
	e.expect(log, "PATCH "+model+" map[isInspectable:[true] license:[brand-new]]")
	if r := e.run("model", "edit", uidA, "--license", "typo"); r.code != exitError || !strings.Contains(r.err, "by, brand-new") {
		t.Errorf("result = %+v", r)
	}
	e.expect(log)
}

func TestEditViewOptions(t *testing.T) {
	e := newEnv(t)
	model := "/models/" + uidA
	log := e.record(204, "", "PATCH "+model, "PATCH "+model+"/options")
	e.ok("model", "edit", uidA, "--price", "10", "--ar", "--shading", "lit", "--background-color", "#ffffff",
		"--orientation-axis", "1,1,0", "--orientation-angle", "34.5")
	e.expect(log,
		"PATCH "+model+" map[isArEnabled:[true] price:[10]]",
		"PATCH "+model+`/options map[background:[{"color":"#ffffff"}] orientation:[{"angle":34.5,"axis":[1,1,0]}] shading:[lit]]`)
	for _, c := range []struct{ flag, value, want string }{
		{"--background-image", "u1", `background:[{"image":"u1"}]`},
		{"--background-environment", "u2", `background:[{"environment":"u2"}]`},
		{"--background-transparent", "", `background:[{"transparent":1}]`},
		{"--orientation-matrix", "1,0,0,0,0,1,0,0,0,0,1,0,0,0,0,1", `orientation:[{"matrix":[1,0,0,0,0,1,0,0,0,0,1,0,0,0,0,1]}]`},
	} {
		args := []string{"model", "edit", uidA, c.flag}
		if c.value != "" {
			args = append(args, c.value)
		}
		e.ok(args...)
		e.expect(log, "PATCH "+model+"/options map["+c.want+"]")
	}
	for _, bad := range [][]string{
		{"--background-color", "white"},
		{"--background-color", "#ffffff", "--background-transparent"},
		{"--orientation-axis", "1,0,0"},
		{"--orientation-axis", "1,0", "--orientation-angle", "3"},
		{"--orientation-matrix", "1,2"},
		{"--price", "-1"},
		{"--tag", ""},
		{"--name", "x", "--category", ""},
	} {
		if r := e.run(append([]string{"model", "edit", uidA}, bad...)...); r.code != exitError {
			t.Errorf("%v: %+v", bad, r)
		}
	}
	e.expect(log)
}

func TestReplaceKeepsState(t *testing.T) {
	e := newEnv(t)
	if err := os.WriteFile("new.glb", []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	log := e.record(204, "", "PUT /models/"+uidA, "PUT /models/"+uidB)
	e.json("GET /models/"+uidA, `{"name":"Draft","publishedAt":null}`)
	e.json("GET /models/"+uidB, `{"name":"Live","publishedAt":"2026-01-01","isAgeRestricted":true,"isDownloadable":true,"status":{"processing":"SUCCEEDED"}}`)
	if r := e.run("model", "replace", uidA, "new.glb"); r.code != exitError {
		t.Errorf("replaced without confirmation: %+v", r)
	}
	e.expect(log)
	e.ok("model", "replace", uidA, "new.glb", "--yes")
	e.expect(log, "PUT /models/"+uidA+" map[isPublished:[false]] modelFile=new.glb")
	e.ok("model", "replace", uidB, "new.glb", "--yes", "--wait")
	e.expect(log, "PUT /models/"+uidB+" map[isAgeRestricted:[true] isInspectable:[true] isPublished:[true]] modelFile=new.glb")
}

func TestExtraArchive(t *testing.T) {
	e := newEnv(t)
	if err := os.WriteFile("extra.zip", []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	base := "/models/" + uidA + "/archives/extra"
	log := e.record(204, "", "POST "+base, "DELETE "+base+"/latest")
	e.json("GET "+base+"/latest", `{"name":"extra.zip","size":1,"metadata":{"count":3}}`)
	if out := e.ok("model", "extra", "view", uidA); out != "name\textra.zip\nsize\t1\nfiles\t3\n" {
		t.Errorf("out = %q", out)
	}
	e.ok("model", "extra", "upload", uidA, "extra.zip", "--yes")
	e.ok("model", "extra", "delete", uidA, "--yes")
	e.expect(log, "POST "+base+" map[] extraFile=extra.zip", "DELETE "+base+"/latest map[]")
}

func TestUserEdit(t *testing.T) {
	e := newEnv(t)
	log := e.record(204, "", "PATCH /me")
	e.json("GET /skills", `{"results":[{"slug":"blender","uid":"s1"},{"slug":"unity","uid":"s2"}]}`)
	e.ok("user", "edit", "--name", "Alice", "--website", "", "--skill", "unity,blender")
	e.expect(log, "PATCH /me map[displayName:[Alice] skills:[s2 s1] website:[]]")
	if r := e.runIn("hunter22\n", "user", "edit", "--password-file", "-"); r.code != 0 || strings.Contains(r.out+r.err, "hunter22") {
		t.Errorf("result = %+v", r)
	}
	e.expect(log, "PATCH /me map[password:[hunter22] passwordConfirmation:[hunter22]]")
	for _, bad := range [][]string{{}, {"--skill", "nope"}, {"--skill", ""}} {
		if r := e.run(append([]string{"user", "edit"}, bad...)...); r.code != exitError {
			t.Errorf("%v: %+v", bad, r)
		}
	}
	e.expect(log)
}

func TestAssets(t *testing.T) {
	e := newEnv(t)
	if err := os.WriteFile("a.png", []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	log := e.record(201, `{"uid":"new"}`, "POST /me/backgrounds", "POST /me/environments")
	e.json("GET /me/backgrounds", `{"results":[{"uri":"https://api.sketchfab.com/v3/backgrounds/b1","name":"Sky","isDefault":false}]}`)
	if out := e.ok("asset", "list", "background"); out != "b1\tSky\tfalse\t\n" {
		t.Errorf("out = %q", out)
	}
	if out := e.ok("asset", "create", "background", "a.png"); out != "new\n" {
		t.Errorf("out = %q", out)
	}
	e.ok("asset", "create", "environment", "a.png", "--name", "Studio")
	e.expect(log, "POST /me/backgrounds map[] image=a.png", "POST /me/environments map[name:[Studio]] environmentFile=a.png")

	log = e.record(204, "", "PATCH /me/environments/e1", "DELETE /me/matcaps/m1")
	e.ok("asset", "rename", "environment", "e1", "New")
	e.ok("asset", "delete", "matcap", "m1", "--yes")
	e.expect(log, "PATCH /me/environments/e1 map[name:[New]]", "DELETE /me/matcaps/m1 map[]")
	for _, bad := range [][]string{
		{"list", "nope"}, {"create", "environment", "a.png"}, {"create", "matcap", "a.png", "--name", "x"},
		{"rename", "matcap", "m1", "x"}, {"delete", "matcap", "../../models/x", "--yes"},
	} {
		if r := e.run(append([]string{"asset"}, bad...)...); r.code != exitError {
			t.Errorf("%v: %+v", bad, r)
		}
	}
}

func TestCollectionEditModels(t *testing.T) {
	e := newEnv(t)
	log := e.record(204, "", "PATCH /collections/"+uidB)
	e.json("GET /collections/"+uidB, `{"name":"Old"}`)
	e.ok("collection", "edit", uidB, "--model", uidA)
	e.expect(log, "PATCH /collections/"+uidB+" map[models:["+uidA+"] name:[Old]]")
}
