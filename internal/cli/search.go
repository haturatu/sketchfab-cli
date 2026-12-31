package cli

import (
	"net/url"
	"strings"

	"github.com/spf13/cobra"

	"github.com/haturatu/sketchfab-cli/internal/api"
	"github.com/haturatu/sketchfab-cli/internal/output"
)

func newSearchCmd(a *app) *cobra.Command {
	return group("search", "Search Sketchfab",
		newSearchModelsCmd(a), newSearchUsersCmd(a), newSearchCollectionsCmd(a))
}

// searchCmd builds a search subcommand. Flags listed in params are copied to
// the query when set.
func searchCmd(a *app, kind string, params map[string]string, print func([]api.Object) error) *cobra.Command {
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
			for flag, param := range params {
				f := cmd.Flags().Lookup(flag)
				if !f.Changed {
					continue
				}
				if values, err := cmd.Flags().GetStringSlice(flag); err == nil {
					query[param] = values
				} else {
					query.Set(param, f.Value.String())
				}
			}
			c, err := a.client(cmd.Context())
			if err != nil {
				return err
			}
			if err := checkLicense(cmd.Context(), c, query.Get("license")); err != nil {
				return err
			}
			items, err := c.List(cmd.Context(), "/search", query, limit)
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
	cmd := searchCmd(a, "models", map[string]string{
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
	}, func(models []api.Object) error {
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
  sf search models chair --license cc0 --max-faces 5000 --json uid,name`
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
	licenseFlag(cmd, new(string), "license slug")
	enumFlag(cmd, new(string), "pbr", "PBR workflow: true, false, metalness or specular", "true", "false", "metalness", "specular")
	enumFlag(cmd, new(string), "archive", "available download format: glb, gltf, usdz or source", "glb", "gltf", "usdz", "source")
	daysFlag(cmd)
	sortFlag(cmd, "likeCount", "viewCount", "publishedAt", "processedAt")
	return cmd
}

func newSearchUsersCmd(a *app) *cobra.Command {
	cmd := searchCmd(a, "users", map[string]string{
		"location": "location", "account": "account", "skill": "skills", "sort": "sort_by",
	}, func(users []api.Object) error {
		t := output.Table{Header: []string{"USERNAME", "NAME", "MODELS", "FOLLOWERS", "URL"}}
		for _, u := range users {
			t.Add(str(u, "username"), str(u, "displayName"), str(u, "modelCount"), str(u, "followerCount"), str(u, "profileUrl"))
		}
		return a.printTable(&t)
	})
	cmd.Flags().String("location", "", "city or country")
	cmd.Flags().StringSlice("skill", nil, "skill slug (repeatable or comma-separated)")
	enumFlag(cmd, new(string), "account", "account type: free, pro or biz", "free", "pro", "biz")
	sortFlag(cmd, "followerCount", "modelCount", "username")
	return cmd
}

func newSearchCollectionsCmd(a *app) *cobra.Command {
	cmd := searchCmd(a, "collections", map[string]string{
		"user": "user", "days": "date", "sort": "sort_by",
	}, a.printCollections)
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
