package cli

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"

	"github.com/spf13/cobra"

	"github.com/haturatu/sketchfab-cli/internal/api"
)

func newOrgCmd(a *app) *cobra.Command {
	cmd := group("org", "Manage organizations and their projects",
		newOrgListCmd(a), newOrgViewCmd(a), newOrgEditCmd(a), newOrgTagsCmd(a), newOrgProjectCmd(a))
	cmd.Long = `Manage organizations (Sketchfab for Teams) and their projects. ORG is a name, a
UID or a URL.

Models and assets of an organization use the same commands as your own, with
--org: see 'sf model', 'sf search models' and 'sf asset'.`
	return cmd
}

func newOrgListCmd(a *app) *cobra.Command {
	return a.listCmd(listing{
		use: "list", short: "List the organizations you belong to",
		endpoint: func(*cobra.Command, *api.Client, []string) (string, url.Values, error) {
			return "/me/orgs", nil, nil
		},
		print: func(orgs []api.Object) error {
			return a.printColumns(orgs, col("USERNAME", "username"), col("NAME", "displayName"),
				col("ROLE", "membership", "role"), col("UID", "uid"), col("URL", "orgUrl"))
		},
	})
}

// orgClient prepares a request about the organization named by an argument.
func (a *app) orgClient(cmd *cobra.Command, arg string) (*api.Client, string, error) {
	path, err := api.OrgPath(arg)
	if err != nil {
		return nil, "", err
	}
	c, err := a.client(cmd.Context())
	if err != nil {
		return nil, "", err
	}
	return c, path, c.RequireAuth()
}

func newOrgViewCmd(a *app) *cobra.Command {
	var jf jsonFlags
	var web bool
	cmd := &cobra.Command{
		Use:   "view ORG",
		Short: "Show an organization",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, path, err := a.orgClient(cmd, args[0])
			if err != nil {
				return err
			}
			org, err := c.Org(cmd.Context(), path)
			if err != nil {
				return err
			}
			if web {
				u := str(org, "orgUrl")
				if u == "" {
					return errors.New("the API did not report the URL of the organization")
				}
				return a.openURL(u)
			}
			if jf.enabled(a) {
				return jf.printOne(a, org)
			}
			return a.printFields([]field{
				{"Username", str(org, "username")},
				{"Name", str(org, "displayName")},
				{"UID", str(org, "uid")},
				{"Tagline", str(org, "tagline")},
				{"Website", str(org, "website")},
				{"URL", str(org, "orgUrl")},
				{"Public profile", str(org, "publicProfileUrl")},
			})
		},
	}
	jf.register(cmd)
	cmd.Flags().BoolVarP(&web, "web", "w", false, "open the organization in a browser")
	return cmd
}

func newOrgEditCmd(a *app) *cobra.Command {
	var profile profileFlags
	cmd := &cobra.Command{
		Use:     "edit ORG",
		Short:   "Change the profile of an organization",
		Long:    "Change the profile of an organization. Only the given options are updated.",
		Example: `  sf org edit my-team --tagline "We scan museums" --website https://example.com`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			form, err := profile.form(a, cmd)
			if err != nil {
				return err
			}
			if len(form) == 0 {
				return errors.New("nothing to change; see 'sf org edit --help'")
			}
			c, path, err := a.orgClient(cmd, args[0])
			if err != nil {
				return err
			}
			if _, err := c.Send(cmd.Context(), http.MethodPatch, path, form); err != nil {
				return err
			}
			a.log.Infof("Updated organization %s", args[0])
			return nil
		},
	}
	profile.register(cmd)
	return cmd
}

func newOrgTagsCmd(a *app) *cobra.Command {
	return a.listCmd(listing{
		use: "tags ORG", short: "List the tags an organization uses", args: cobra.ExactArgs(1),
		flags: func(cmd *cobra.Command) { sortFlag(cmd, "createdAt") },
		endpoint: func(cmd *cobra.Command, _ *api.Client, args []string) (string, url.Values, error) {
			query := url.Values{}
			flagQuery(cmd, map[string]string{"sort": "sort_by"}, query)
			path, err := api.OrgPath(args[0])
			return path + "/tags", query, err
		},
		print: func(tags []api.Object) error {
			return a.printColumns(tags, col("SLUG", "slug"), col("NAME", "name"))
		},
	})
}

func newOrgProjectCmd(a *app) *cobra.Command {
	return group("project", "Manage the projects of an organization",
		newProjectListCmd(a), newProjectViewCmd(a), newProjectCreateCmd(a), newProjectRenameCmd(a),
		a.deleteCmd("delete ORG PROJECT", "Delete a project", "project", 2, projectPath))
}

// projectPath returns the endpoint of a project from ORG and PROJECT arguments.
func projectPath(args []string) (string, error) {
	path, err := api.OrgPath(args[0])
	if err != nil {
		return "", err
	}
	if !refPattern.MatchString(args[1]) {
		return "", fmt.Errorf("%q is not a project UID", args[1])
	}
	return path + "/projects/" + args[1], nil
}

func newProjectListCmd(a *app) *cobra.Command {
	return a.listCmd(listing{
		use: "list ORG", short: "List projects", args: cobra.ExactArgs(1),
		flags: func(cmd *cobra.Command) {
			cmd.Flags().StringP("query", "q", "", "only projects matching these keywords")
			cmd.Flags().String("parent", "", "only projects inside this one (`uid`)")
			cmd.Flags().Int("depth", 0, "only projects at this depth")
			enumFlag(cmd, new(string), "sort", "sort key: name or updatedAt", "name", "updatedAt")
			// Filtering by position is a search, which cannot be sorted.
			cmd.MarkFlagsMutuallyExclusive("parent", "sort")
			cmd.MarkFlagsMutuallyExclusive("depth", "sort")
		},
		endpoint: func(cmd *cobra.Command, _ *api.Client, args []string) (string, url.Values, error) {
			path, err := api.OrgPath(args[0])
			if err != nil {
				return "", nil, err
			}
			query := url.Values{}
			flagQuery(cmd, map[string]string{"query": "q", "parent": "parent", "depth": "depth", "sort": "sort_by"}, query)
			if query.Has("parent") || query.Has("depth") {
				query.Set("type", "projects")
				return path + "/search", query, nil
			}
			return path + "/projects", query, nil
		},
		print: func(projects []api.Object) error {
			return a.printColumns(projects, col("UID", "uid"), col("NAME", "name"), col("MODELS", "modelCount"),
				col("MEMBERS", "memberCount"), col("UPDATED", "updatedAt"))
		},
	})
}

func newProjectViewCmd(a *app) *cobra.Command {
	var jf jsonFlags
	cmd := &cobra.Command{
		Use:   "view ORG PROJECT",
		Short: "Show a project",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			path, err := projectPath(args)
			if err != nil {
				return err
			}
			c, _, err := a.orgClient(cmd, args[0])
			if err != nil {
				return err
			}
			project, err := c.Get(cmd.Context(), path, nil, nil)
			if err != nil {
				return err
			}
			if jf.enabled(a) {
				return jf.printOne(a, project)
			}
			return a.printFields([]field{
				{"Name", str(project, "name")},
				{"UID", str(project, "uid")},
				{"Slug", str(project, "slug")},
				{"Organization", str(project, "org", "username")},
				{"Models", str(project, "modelCount")},
				{"Members", str(project, "memberCount")},
				{"Updated", date(str(project, "updatedAt"))},
			})
		},
	}
	jf.register(cmd)
	return cmd
}

// sendProject submits a project name. The reference documents it as a query
// parameter, unlike every other write, so it is sent both ways.
func sendProject(cmd *cobra.Command, c *api.Client, method, path, name string) (api.Object, error) {
	path += "?" + url.Values{"name": {name}}.Encode()
	return c.Send(cmd.Context(), method, path, api.Form{{Name: "name", Value: name}})
}

func newProjectCreateCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "create ORG NAME",
		Short: "Create a project and print its UID",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, path, err := a.orgClient(cmd, args[0])
			if err != nil {
				return err
			}
			project, err := sendProject(cmd, c, http.MethodPost, path+"/projects", args[1])
			if err != nil {
				return err
			}
			_, err = fmt.Fprintln(a.out, str(project, "uid"))
			return err
		},
	}
}

func newProjectRenameCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "rename ORG PROJECT NAME",
		Short: "Rename a project",
		Args:  cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			path, err := projectPath(args)
			if err != nil {
				return err
			}
			c, _, err := a.orgClient(cmd, args[0])
			if err != nil {
				return err
			}
			project, err := sendProject(cmd, c, http.MethodPatch, path, args[2])
			if err != nil {
				return err
			}
			// The reference does not say which fields can be changed.
			if name := str(project, "name"); name != "" && name != args[2] {
				return fmt.Errorf("the API accepted the request but kept the name %q", name)
			}
			a.log.Infof("Renamed project %s", args[1])
			return nil
		},
	}
}
