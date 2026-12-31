package cli

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/spf13/cobra"

	"github.com/haturatu/sketchfab-cli/internal/api"
)

// profileTexts maps flags to the profile fields shared by users and
// organizations.
var profileTexts = []struct{ flag, field, usage string }{
	{"name", "displayName", "display name"},
	{"bio", "biography", "biography"},
	{"tagline", "tagline", "tagline"},
	{"website", "website", "website URL"},
	{"city", "city", "city"},
	{"country", "country", "country"},
	{"twitter", "twitterUsername", "Twitter username"},
	{"facebook", "facebookUsername", "Facebook username"},
	{"linkedin", "linkedinUsername", "LinkedIn username"},
}

type profileFlags struct{ bioFile string }

func (p *profileFlags) register(cmd *cobra.Command) {
	for _, t := range profileTexts {
		cmd.Flags().String(t.flag, "", t.usage)
	}
	cmd.Flags().StringVar(&p.bioFile, "bio-file", "", "read the biography from `file` (\"-\" for stdin)")
	cmd.MarkFlagsMutuallyExclusive("bio", "bio-file")
}

func (p *profileFlags) form(a *app, cmd *cobra.Command) (api.Form, error) {
	var form api.Form
	for _, t := range profileTexts {
		if f := cmd.Flags().Lookup(t.flag); f.Changed {
			form.Add(t.field, f.Value.String())
		}
	}
	if cmd.Flags().Changed("bio-file") {
		text, err := a.readTextFile(p.bioFile)
		if err != nil {
			return nil, err
		}
		form.Add("biography", text)
	}
	return form, nil
}

func newUserEditCmd(a *app) *cobra.Command {
	var profile profileFlags
	var passwordFile string
	var skills []string
	cmd := &cobra.Command{
		Use:   "edit",
		Short: "Change your own profile",
		Long:  "Change your own profile. Only the given options are updated; --skill replaces the whole list.",
		Example: `  sf user edit --tagline "Character artist" --website https://example.com
  sf user edit --bio-file bio.md --skill blender,substance`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if profile.bioFile == "-" && passwordFile == "-" {
				return errors.New("only one option can read from stdin")
			}
			form, err := profile.form(a, cmd)
			if err != nil {
				return err
			}
			password, err := a.readPassword(passwordFile)
			if err != nil {
				return err
			}
			if password != "" {
				form.Add("password", password)
				form.Add("passwordConfirmation", password)
			}
			c, err := a.client(cmd.Context())
			if err != nil {
				return err
			}
			if err := c.RequireAuth(); err != nil {
				return err
			}
			if cmd.Flags().Changed("skill") {
				uids, err := skillUIDs(cmd, c, skills)
				if err != nil {
					return err
				}
				form.Add("skills", uids...)
			}
			if len(form) == 0 {
				return errors.New("nothing to change; see 'sf user edit --help'")
			}
			if _, err := c.Send(cmd.Context(), http.MethodPatch, "/me", form); err != nil {
				return err
			}
			a.log.Infof("Updated your profile")
			return nil
		},
	}
	profile.register(cmd)
	cmd.Flags().StringSliceVar(&skills, "skill", nil, "skill slug (repeatable or comma-separated)")
	cmd.Flags().StringVar(&passwordFile, "password-file", "", "read a new account password from `file` (\"-\" for stdin)")
	return cmd
}

// skillUIDs translates slugs, which people can read, into the UIDs that
// profile updates require.
func skillUIDs(cmd *cobra.Command, c *api.Client, slugs []string) ([]string, error) {
	if len(slugs) == 0 {
		return nil, errEmptyList("skill")
	}
	all, err := c.List(cmd.Context(), "/skills", nil, 0)
	if err != nil {
		return nil, err
	}
	known := map[string]string{}
	var available []string
	for _, s := range all {
		known[str(s, "slug")] = str(s, "uid")
		available = append(available, str(s, "slug"))
	}
	var uids []string
	for _, slug := range slugs {
		uid := known[slug]
		if uid == "" {
			return nil, fmt.Errorf("unknown skill %q; available: %s", slug, strings.Join(available, ", "))
		}
		uids = append(uids, uid)
	}
	return uids, nil
}

// errEmptyList rejects lists the form encoding cannot express.
func errEmptyList(flag string) error {
	return fmt.Errorf("--%s needs at least one value; the API has no documented way to clear the list", flag)
}
