package cli

import (
	"fmt"
	"net/url"
	"path"

	"github.com/spf13/cobra"

	"github.com/haturatu/sketchfab-cli/internal/api"
)

// catalog describes the reference data that other commands take as values.
type catalog struct {
	name, short, path string
	columns           []column
	// bySlug is set when the detail endpoint takes a slug. Others only take a
	// UID, so slugs are looked up in the list.
	bySlug bool
	sort   []string
}

func newCategoryCmd(a *app) *cobra.Command {
	return a.catalogCmd(catalog{
		name: "category", short: "Show the categories of models", path: "/categories",
		columns: []column{col("SLUG", "slug"), col("NAME", "name"), col("UID", "uid")},
		sort:    []string{"slug"},
	})
}

func newTagCmd(a *app) *cobra.Command {
	return a.catalogCmd(catalog{
		name: "tag", short: "Show the tags of models", path: "/tags", bySlug: true,
		columns: []column{col("SLUG", "slug"), col("NAME", "name")},
	})
}

func newSkillCmd(a *app) *cobra.Command {
	return a.catalogCmd(catalog{
		name: "skill", short: "Show the skills of users", path: "/skills", bySlug: true,
		columns: []column{col("SLUG", "slug"), col("NAME", "name"), col("UID", "uid")},
	})
}

func newLicenseCmd(a *app) *cobra.Command {
	return a.catalogCmd(catalog{
		name: "license", short: "Show the licenses of models", path: "/licenses",
		columns: []column{col("SLUG", "slug"), col("NAME", "fullName"), col("REQUIREMENTS", "requirements"), col("URL", "url")},
	})
}

func (a *app) catalogCmd(cat catalog) *cobra.Command {
	list := a.listCmd(listing{
		use: "list", short: "List them", public: true,
		flags: func(cmd *cobra.Command) {
			if cat.sort != nil {
				sortFlag(cmd, cat.sort...)
			}
		},
		endpoint: func(cmd *cobra.Command, _ *api.Client, _ []string) (string, url.Values, error) {
			query := url.Values{}
			flagQuery(cmd, map[string]string{"sort": "sort_by"}, query)
			return cat.path, query, nil
		},
		print: func(items []api.Object) error { return a.printColumns(items, cat.columns...) },
	})
	var jf jsonFlags
	view := &cobra.Command{
		Use:   "view SLUG",
		Short: "Show one by slug",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !refPattern.MatchString(args[0]) {
				return fmt.Errorf("%q is not a %s slug", args[0], cat.name)
			}
			c, err := a.client(cmd.Context())
			if err != nil {
				return err
			}
			var item api.Object
			if cat.bySlug {
				if item, err = c.Get(cmd.Context(), cat.path+"/"+args[0], nil, nil); err != nil {
					return err
				}
			} else {
				items, err := c.List(cmd.Context(), cat.path, nil, 0)
				if err != nil {
					return err
				}
				for _, i := range items {
					if str(i, "slug") == args[0] || path.Base(str(i, "uri")) == args[0] {
						item = i
					}
				}
				if item == nil {
					return fmt.Errorf("unknown %s %q; see 'sf %s list'", cat.name, args[0], cat.name)
				}
			}
			if jf.enabled(a) {
				return jf.printOne(a, item)
			}
			var fields []field
			for _, c := range cat.columns {
				fields = append(fields, field{c.header, str(item, c.path...)})
			}
			return a.printFields(fields)
		},
	}
	jf.register(view)
	return group(cat.name, cat.short, list, view)
}
