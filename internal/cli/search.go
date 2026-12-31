package cli

import (
	"errors"
	"fmt"
	"maps"
	"net/url"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/haturatu/sketchfab-cli/internal/api"
	"github.com/haturatu/sketchfab-cli/internal/output"
)

func newSearchCmd(a *app) *cobra.Command {
	return group("search", "Search Sketchfab",
		newSearchModelsCmd(a), newSearchUsersCmd(a), newSearchCollectionsCmd(a))
}

// searchScope chooses the endpoint of a search and the parameters its flags
// set there.
type searchScope func(*cobra.Command, *api.Client) (string, map[string]string, error)

func everywhere(params map[string]string) searchScope {
	return func(*cobra.Command, *api.Client) (string, map[string]string, error) { return "/search", params, nil }
}

func searchCmd(a *app, kind string, scope searchScope, print func([]api.Object) error) *cobra.Command {
	var jf jsonFlags
	var limit int
	cmd := &cobra.Command{
		Use:   kind + " [KEYWORD...]",
		Short: "Search " + kind,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := checkLimit(limit); err != nil {
				return err
			}
			query := url.Values{"type": {kind}}
			if len(args) > 0 {
				query.Set("q", strings.Join(args, " "))
			}
			c, err := a.client(cmd.Context())
			if err != nil {
				return err
			}
			path, params, err := scope(cmd, c)
			if err != nil {
				return err
			}
			flagQuery(cmd, params, query)
			if err := checkLicense(cmd.Context(), c, query.Get("license")); err != nil {
				return err
			}
			items, err := c.List(cmd.Context(), path, query, limit)
			if err != nil {
				return err
			}
			if jf.enabled(a) {
				return jf.printList(a, items)
			}
			return print(items)
		},
	}
	jf.register(cmd)
	limitFlag(cmd, &limit)
	return cmd
}

func newSearchModelsCmd(a *app) *cobra.Command {
	var mine bool
	params := map[string]string{
		"downloadable":   "downloadable",
		"animated":       "animated",
		"rigged":         "rigged",
		"staffpicked":    "staffpicked",
		"sound":          "sound",
		"license":        "license",
		"pbr":            "pbr_type",
		"min-faces":      "min_face_count",
		"max-faces":      "max_face_count",
		"user":           "user",
		"tag":            "tags",
		"category":       "categories",
		"collection":     "collection",
		"days":           "date",
		"sort":           "sort_by",
		"file-format":    "file_format",
		"archive":        "available_archive_type",
		"max-size":       "archives_max_size",
		"max-resolution": "archives_texture_max_resolution",

		"max-uv-layers":        "max_uv_layer_count",
		"archive-max-faces":    "archives_max_face_count",
		"archive-max-vertices": "archives_max_vertex_count",
		"archive-max-textures": "archives_max_texture_count",
		"all-archives":         "archives_flavours",
	}
	// Organization searches have their own set of parameters.
	orgParams := map[string]string{
		"user": "users", "tag": "orgTags", "project": "projects", "folder": "folders", "visibility": "visibility",
		"download-type": "downloadable", "pbr": "pbr",
	}
	for _, flag := range []string{"animated", "rigged", "min-faces", "max-faces", "file-format", "archive", "max-size",
		"max-resolution", "archive-max-faces", "archive-max-vertices", "archive-max-textures", "all-archives"} {
		orgParams[flag] = params[flag]
	}
	scope := func(cmd *cobra.Command, c *api.Client) (string, map[string]string, error) {
		path, supported, where := "/search", params, "--org"
		switch {
		case a.org != "":
			path, supported, where = strings.TrimSuffix(c.ModelsPath, "/models")+"/search", orgParams, "a search without --org"
			if pbr := cmd.Flags().Lookup("pbr"); pbr.Changed && pbr.Value.String() != "true" && pbr.Value.String() != "false" {
				return "", nil, errors.New("--pbr only takes true or false with --org")
			}
		case mine:
			path, supported = "/me/search", maps.Clone(params)
			supported["processing"] = "processing_status"
			delete(supported, "user")
			if err := c.RequireAuth(); err != nil {
				return "", nil, err
			}
		}
		var err error
		cmd.Flags().Visit(func(f *pflag.Flag) {
			_, common := params[f.Name]
			_, org := orgParams[f.Name]
			if _, ok := supported[f.Name]; ok || err != nil || !common && !org && f.Name != "processing" {
				return
			}
			switch {
			case f.Name == "processing":
				where = "--mine"
			case f.Name == "user" && mine:
				where = "a search without --mine"
			}
			err = fmt.Errorf("--%s needs %s", f.Name, where)
		})
		return path, supported, err
	}
	cmd := searchCmd(a, "models", scope, func(models []api.Object) error {
		t := output.Table{Header: []string{"UID", "NAME", "AUTHOR", "FACES", "LICENSE", "DL"}}
		for _, m := range models {
			dl := "no"
			if m["isDownloadable"] == true {
				dl = "yes"
			}
			t.Add(str(m, "uid"), str(m, "name"), str(m, "user", "username"), str(m, "faceCount"), licenseName(m), dl)
		}
		return a.printTable(&t)
	})
	cmd.Example = `  sf search models "anime character" --rigged --downloadable
  sf search models chair --license cc0 --max-faces 5000 --json uid,name
  sf search models --mine --processing failed
  sf search models --org my-team chair --visibility private`
	fl := cmd.Flags()
	fl.Bool("downloadable", false, "only downloadable models")
	fl.Bool("animated", false, "only animated models")
	fl.Bool("rigged", false, "only rigged models")
	fl.Bool("staffpicked", false, "only staff picks")
	fl.Bool("sound", false, "only models with sound")
	fl.Int("min-faces", 0, "minimum face count")
	fl.Int("max-faces", 0, "maximum face count")
	fl.StringP("user", "u", "", "only models by this username")
	fl.StringSliceP("tag", "t", nil, "tag slug (repeatable or comma-separated)")
	fl.StringSlice("category", nil, "category slug (repeatable or comma-separated)")
	fl.String("collection", "", "only models in this collection (UID)")
	fl.String("file-format", "", "uploaded file format, such as blend or fbx")
	fl.Int64("max-size", 0, "maximum archive size in bytes")
	fl.Int("max-resolution", 0, "maximum texture resolution in pixels")
	fl.Int("max-uv-layers", 0, "maximum number of UV layers")
	fl.Int("archive-max-faces", 0, "maximum face count of the download")
	fl.Int("archive-max-vertices", 0, "maximum vertex count of the download")
	fl.Int("archive-max-textures", 0, "maximum texture count of the download")
	fl.Bool("all-archives", false, "report every texture resolution of each format in the \"archives\" JSON field")
	fl.BoolVar(&mine, "mine", false, "search your own models")
	enumFlag(cmd, new(string), "processing", "processing state: pending, processing, succeeded or failed; with --mine", "pending", "processing", "succeeded", "failed")
	a.orgFlag(cmd, "search the models of this organization")
	fl.StringSlice("project", nil, "only models in this project (`uid`); with --org")
	fl.StringSlice("folder", nil, "only models in this folder (`uid`); with --org")
	enumFlag(cmd, new(string), "visibility", "public, private, protected or org; with --org", "public", "private", "protected", "org")
	enumFlag(cmd, new(string), "download-type", "who can download: free or org; with --org", "free", "org")
	cmd.MarkFlagsMutuallyExclusive("mine", "org")
	licenseFlag(cmd, new(string), "license slug")
	enumFlag(cmd, new(string), "pbr", "PBR workflow: true, false, metalness or specular", "true", "false", "metalness", "specular")
	enumFlag(cmd, new(string), "archive", "available download format: glb, gltf, usdz or source", "glb", "gltf", "usdz", "source")
	daysFlag(cmd)
	sortFlag(cmd, "likeCount", "viewCount", "publishedAt", "processedAt")
	return cmd
}

func newSearchUsersCmd(a *app) *cobra.Command {
	cmd := searchCmd(a, "users", everywhere(map[string]string{
		"location": "location", "account": "account", "skill": "skills", "sort": "sort_by",
	}), a.printUsers)
	cmd.Flags().String("location", "", "city or country")
	cmd.Flags().StringSlice("skill", nil, "skill slug (repeatable or comma-separated)")
	enumFlag(cmd, new(string), "account", "account type: free, pro or biz", "free", "pro", "biz")
	sortFlag(cmd, "followerCount", "modelCount", "username")
	return cmd
}

func newSearchCollectionsCmd(a *app) *cobra.Command {
	cmd := searchCmd(a, "collections", everywhere(map[string]string{
		"user": "user", "days": "date", "sort": "sort_by",
	}), a.printCollections)
	cmd.Flags().StringP("user", "u", "", "only collections by this username")
	daysFlag(cmd)
	sortFlag(cmd, "createdAt", "modelCount", "subscriberCount")
	return cmd
}

func daysFlag(cmd *cobra.Command) {
	enumFlag(cmd, new(string), "days", "only results from the last 1, 7 or 31 days", "1", "7", "31")
}

// sortFlag offers each key in ascending and, with a "-" prefix, descending order.
func sortFlag(cmd *cobra.Command, keys ...string) {
	values := []string{}
	for _, k := range keys {
		values = append(values, k, "-"+k)
	}
	enumFlag(cmd, new(string), "sort", "sort key, descending with a \"-\" prefix: "+strings.Join(keys, ", "), values...)
}
