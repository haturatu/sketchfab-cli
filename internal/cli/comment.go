package cli

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/spf13/cobra"

	"github.com/haturatu/sketchfab-cli/internal/api"
	"github.com/haturatu/sketchfab-cli/internal/output"
)

func newCommentCmd(a *app) *cobra.Command {
	return group("comment", "Read and write comments",
		newCommentListCmd(a), newCommentViewCmd(a), newCommentCreateCmd(a), newCommentDeleteCmd(a))
}

func newCommentListCmd(a *app) *cobra.Command {
	var user string
	return a.listCmd(listing{
		use: "list [MODEL]", short: "List the comments on a model or by a user",
		example: `  sf comment list MODEL_UID --sort -createdAt
  sf comment list --user Sketchfab --json uid,body`,
		args: cobra.MaximumNArgs(1), public: true,
		flags: func(cmd *cobra.Command) {
			cmd.Flags().StringVarP(&user, "user", "u", "", "only comments by this user")
			sortFlag(cmd, "createdAt")
		},
		endpoint: func(cmd *cobra.Command, _ *api.Client, args []string) (string, url.Values, error) {
			query := url.Values{}
			flagQuery(cmd, map[string]string{"sort": "sort_by"}, query)
			if len(args) == 0 && user == "" {
				return "", nil, errors.New("pass a model or --user")
			}
			if len(args) > 0 {
				uid, err := api.ParseModelUID(args[0])
				if err != nil {
					return "", nil, err
				}
				query.Set("model", uid)
			}
			if user != "" {
				name, err := api.ParseUser(user)
				if err != nil {
					return "", nil, err
				}
				query.Set("user", name)
			}
			return "/comments", query, nil
		},
		print: func(items []api.Object) error {
			return a.printColumns(items, col("UID", "uid"), col("AUTHOR", "user", "username"),
				col("CREATED", "createdAt"), col("COMMENT", "body"))
		},
	})
}

func commentUID(arg string) (string, error) {
	if !refPattern.MatchString(arg) {
		return "", fmt.Errorf("%q is not a comment UID", arg)
	}
	return arg, nil
}

func newCommentViewCmd(a *app) *cobra.Command {
	var jf jsonFlags
	cmd := &cobra.Command{
		Use:   "view COMMENT",
		Short: "Show a comment",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			uid, err := commentUID(args[0])
			if err != nil {
				return err
			}
			c, err := a.client(cmd.Context())
			if err != nil {
				return err
			}
			comment, err := c.Get(cmd.Context(), "/comments/"+uid, nil, nil)
			if err != nil {
				return err
			}
			if jf.enabled(a) {
				return jf.printOne(a, comment)
			}
			if err := a.printFields([]field{
				{"UID", str(comment, "uid")},
				{"Author", str(comment, "user", "username")},
				{"Model", str(comment, "model", "uid")},
				{"Created", date(str(comment, "createdAt"))},
			}); err != nil {
				return err
			}
			_, err = fmt.Fprintf(a.out, "\n%s\n", output.CleanText(str(comment, "body")))
			return err
		},
	}
	jf.register(cmd)
	return cmd
}

func newCommentCreateCmd(a *app) *cobra.Command {
	var body, bodyFile string
	cmd := &cobra.Command{
		Use:   "create MODEL",
		Short: "Comment on a model and print the UID of the comment",
		Example: `  sf comment create MODEL_UID --body "Great topology!"
  sf comment create MODEL_UID --body-file comment.md`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, uid, err := a.ownModel(cmd, args[0])
			if err != nil {
				return err
			}
			if bodyFile != "" {
				if body, err = a.readTextFile(bodyFile); err != nil {
					return err
				}
			}
			if strings.TrimSpace(body) == "" {
				return errors.New("the comment is empty; pass --body or --body-file")
			}
			created, err := c.Send(cmd.Context(), http.MethodPost, "/comments",
				api.Form{{Name: "model", Value: uid}, {Name: "body", Value: body}})
			if err != nil {
				return err
			}
			_, err = fmt.Fprintln(a.out, str(created, "uid"))
			return err
		},
	}
	cmd.Flags().StringVarP(&body, "body", "b", "", "text of the comment")
	cmd.Flags().StringVarP(&bodyFile, "body-file", "F", "", "read the text from `file` (\"-\" for stdin)")
	cmd.MarkFlagsMutuallyExclusive("body", "body-file")
	return cmd
}

func newCommentDeleteCmd(a *app) *cobra.Command {
	return a.deleteCmd("delete COMMENT", "Delete one of your comments", "comment", 1,
		func(args []string) (string, error) {
			uid, err := commentUID(args[0])
			return "/comments/" + uid, err
		})
}

// deleteCmd builds a command that deletes one item after a confirmation. The
// last argument identifies the item to the user; target returns its endpoint.
func (a *app) deleteCmd(use, short, kind string, nargs int, target func([]string) (string, error)) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   use,
		Short: short,
		Args:  cobra.ExactArgs(nargs),
		RunE: func(cmd *cobra.Command, args []string) error {
			path, err := target(args)
			if err != nil {
				return err
			}
			c, err := a.client(cmd.Context())
			if err != nil {
				return err
			}
			if err := c.RequireAuth(); err != nil {
				return err
			}
			name := kind + " " + args[nargs-1]
			if err := a.confirm(cmd.Context(), yes, fmt.Sprintf("Permanently delete %s?", name)); err != nil {
				return err
			}
			if err := c.Delete(cmd.Context(), path, nil); err != nil {
				return err
			}
			a.log.Infof("Deleted %s", name)
			return nil
		},
	}
	yesFlag(cmd, &yes)
	return cmd
}
