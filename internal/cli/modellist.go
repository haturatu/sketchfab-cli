package cli

import (
	"errors"
	"fmt"
	"net/url"

	"github.com/spf13/cobra"

	"github.com/haturatu/sketchfab-cli/internal/api"
)

func newModelListCmd(a *app) *cobra.Command {
	var user, likedBy string
	var liked, purchased, public bool
	return a.listCmd(listing{
		use: "list", short: "List your models, or those of a user or an organization",
		long: `List your models, or those of a user or an organization.

Models of others only include public ones. Use 'sf search models' for more
filters.`,
		example: `  sf model list --limit 100
  sf model list --json uid,name,viewerUrl
  sf model list --user Smithsonian --sort -viewCount
  sf model list --liked
  sf model list --org my-team --project PROJECT_UID`,
		public: true,
		flags: func(cmd *cobra.Command) {
			fl := cmd.Flags()
			fl.StringVarP(&user, "user", "u", "", "list the models of this user")
			fl.BoolVar(&liked, "liked", false, "list the models you like")
			fl.StringVar(&likedBy, "liked-by", "", "list the models this `user` likes")
			fl.BoolVar(&purchased, "purchased", false, "list the models you bought")
			fl.BoolVar(&public, "public", false, "list the models of everyone")
			a.orgFlag(cmd, "list the models of this organization")
			fl.StringP("query", "q", "", "only models matching these keywords")
			fl.Bool("downloadable", false, "only downloadable models")
			fl.String("since", "", "only models published since this `date` (YYYY-MM-DD); with --user or --public")
			fl.Bool("include-restricted", false, "include age-restricted models; with --user or --public")
			fl.StringSlice("project", nil, "only models in this project (`uid`); with --org")
			fl.StringSlice("folder", nil, "only models in this folder (`uid`); with --org")
			enumFlag(cmd, new(string), "visibility", "only models with this visibility; with --org", "public", "private", "protected", "org")
			fl.String("sort", "", "sort `key`, descending with a \"-\" prefix; createdAt and viewCount work for most lists, likedAt for likes")
			cmd.MarkFlagsMutuallyExclusive("user", "liked", "liked-by", "purchased", "public")
			cmd.MarkFlagsMutuallyExclusive("org", "liked", "liked-by", "purchased", "public")
		},
		endpoint: func(cmd *cobra.Command, c *api.Client, _ []string) (string, url.Values, error) {
			changed := cmd.Flags().Changed
			query := url.Values{}
			// Each source supports other filters; name the ones that work.
			pick := func(path string, params map[string]string) (string, url.Values, error) {
				for _, flag := range []string{"query", "downloadable", "since", "include-restricted", "project", "folder", "visibility", "sort"} {
					if changed(flag) && params[flag] == "" {
						return "", nil, fmt.Errorf("--%s does not work with this list; see 'sf model list --help' or 'sf search models'", flag)
					}
				}
				flagQuery(cmd, params, query)
				return path, query, nil
			}
			name := user
			if likedBy != "" {
				name = likedBy
			}
			if name != "" {
				var err error
				if name, err = api.ParseUser(name); err != nil {
					return "", nil, err
				}
			}
			publicParams := map[string]string{
				"downloadable": "downloadable", "since": "published_since", "include-restricted": "restricted", "sort": "sort_by",
			}
			switch {
			case a.org != "":
				if name != "" {
					query.Set("users", name)
				}
				return pick(c.ModelsPath, map[string]string{
					"query": "q", "project": "projects", "folder": "folders", "visibility": "visibility", "sort": "sort_by",
				})
			case likedBy != "":
				query.Set("liked_by", name)
				return pick("/models", map[string]string{"sort": "sort_by"})
			case user != "" && changed("query"):
				query.Set("user", name)
				query.Set("type", "models")
				return pick("/search", map[string]string{"query": "q", "downloadable": "downloadable", "sort": "sort_by"})
			case user != "" || public:
				if user != "" {
					query.Set("user", name)
				}
				return pick("/models", publicParams)
			}
			if err := c.RequireAuth(); err != nil {
				return "", nil, err
			}
			switch {
			case liked:
				return pick("/me/likes", map[string]string{"sort": "sort_by"})
			case purchased:
				return pick("/me/models/purchases", map[string]string{"query": "q"})
			case changed("query") || changed("sort"):
				query.Set("type", "models")
				return pick("/me/search", map[string]string{"query": "q", "downloadable": "downloadable", "sort": "sort_by"})
			}
			return pick("/me/models", map[string]string{"downloadable": "downloadable"})
		},
		print: func(models []api.Object) error {
			if liked || likedBy != "" || purchased || public {
				return a.printColumns(models, col("UID", "uid"), col("NAME", "name"),
					col("AUTHOR", "user", "username"), col("CREATED", "createdAt"))
			}
			for _, m := range models {
				m["status"] = a.modelStatus(m)
			}
			return a.printColumns(models, col("UID", "uid"), col("NAME", "name"), col("STATUS", "status"), col("CREATED", "createdAt"))
		},
	})
}

func newCollectionListCmd(a *app) *cobra.Command {
	var user string
	var subscribed, public bool
	return a.listCmd(listing{
		use: "list", short: "List your collections, or those of a user", public: true,
		flags: func(cmd *cobra.Command) {
			fl := cmd.Flags()
			fl.StringVarP(&user, "user", "u", "", "list the collections of this user")
			fl.BoolVar(&subscribed, "subscribed", false, "list the collections you subscribed to")
			fl.BoolVar(&public, "public", false, "list the collections of everyone")
			fl.String("since", "", "only collections created since this `date` (YYYY-MM-DD); with --user or --public")
			fl.Bool("include-restricted", false, "include age-restricted collections; with --user or --public")
			sortFlag(cmd, "createdAt", "subscriberCount")
			cmd.MarkFlagsMutuallyExclusive("user", "subscribed", "public")
		},
		endpoint: func(cmd *cobra.Command, c *api.Client, _ []string) (string, url.Values, error) {
			query := url.Values{}
			flagQuery(cmd, map[string]string{"since": "created_since", "include-restricted": "restricted", "sort": "sort_by"}, query)
			switch {
			case user != "":
				name, err := api.ParseUser(user)
				query.Set("user", name)
				return "/collections", query, err
			case public:
				return "/collections", query, nil
			case len(query) > 0:
				return "", nil, errors.New("--since, --include-restricted and --sort need --user or --public")
			case subscribed:
				return "/me/subscriptions", nil, c.RequireAuth()
			}
			return "/me/collections", nil, c.RequireAuth()
		},
		print: a.printCollections,
	})
}
