package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"

	"github.com/spf13/cobra"

	"github.com/haturatu/sketchfab-cli/internal/api"
	"github.com/haturatu/sketchfab-cli/internal/output"
)

func newCollectionCmd(a *app) *cobra.Command {
	return group("collection", "Manage collections",
		newCollectionListCmd(a), newCollectionViewCmd(a), newCollectionCreateCmd(a), newCollectionEditCmd(a),
		newCollectionAddCmd(a), newCollectionRemoveCmd(a), newCollectionDeleteCmd(a))
}

func (a *app) printCollections(items []api.Object) error {
	t := output.Table{Header: []string{"UID", "NAME", "OWNER", "MODELS", "UPDATED"}}
	for _, c := range items {
		t.Add(str(c, "uid"), str(c, "name"), str(c, "user", "username"), str(c, "modelCount"), date(str(c, "updatedAt")))
	}
	return a.printTable(&t)
}

func newCollectionListCmd(a *app) *cobra.Command {
	var jf jsonFlags
	var limit int
	var user string
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List your collections, or those of a user",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := checkLimit(limit); err != nil {
				return err
			}
			c, err := a.client(cmd.Context())
			if err != nil {
				return err
			}
			path, query := "/me/collections", url.Values{}
			if user != "" {
				name, err := api.ParseUser(user)
				if err != nil {
					return err
				}
				path = "/collections"
				query.Set("user", name)
			} else if err := c.RequireAuth(); err != nil {
				return err
			}
			items, err := c.List(cmd.Context(), path, query, limit)
			if err != nil {
				return err
			}
			if jf.enabled(a) {
				return jf.printList(a, items)
			}
			return a.printCollections(items)
		},
	}
	jf.register(cmd)
	limitFlag(cmd, &limit)
	cmd.Flags().StringVarP(&user, "user", "u", "", "list the collections of this user")
	return cmd
}

func newCollectionViewCmd(a *app) *cobra.Command {
	var jf jsonFlags
	var limit int
	cmd := &cobra.Command{
		Use:   "view COLLECTION",
		Short: "Show a collection and its models",
		Long:  "Show a collection and its models. JSON output holds the collection's own fields, with the models in \"models\".",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := checkLimit(limit); err != nil {
				return err
			}
			uid, err := api.ParseCollectionUID(args[0])
			if err != nil {
				return err
			}
			c, err := a.client(cmd.Context())
			if err != nil {
				return err
			}
			col, err := c.Get(cmd.Context(), "/collections/"+uid, nil, nil)
			if err != nil {
				return err
			}
			models, err := c.List(cmd.Context(), "/collections/"+uid+"/models", nil, limit)
			if err != nil {
				return err
			}
			if jf.enabled(a) {
				col["models"] = models
				return jf.printOne(a, col)
			}
			if a.outTTY {
				if err := a.printFields([]field{
					{"Name", str(col, "name")},
					{"UID", uid},
					{"Owner", str(col, "user", "username")},
					{"Models", str(col, "modelCount")},
					{"Description", str(col, "description")},
				}); err != nil {
					return err
				}
				fmt.Fprintln(a.out)
			}
			t := output.Table{Header: []string{"UID", "NAME", "AUTHOR"}}
			for _, m := range models {
				t.Add(str(m, "uid"), str(m, "name"), str(m, "user", "username"))
			}
			return a.printTable(&t)
		},
	}
	jf.register(cmd)
	limitFlag(cmd, &limit)
	return cmd
}

func newCollectionCreateCmd(a *app) *cobra.Command {
	var description string
	cmd := &cobra.Command{
		Use:   "create NAME [MODEL...]",
		Short: "Create a collection and print its UID",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			uids, err := modelUIDs(args[1:])
			if err != nil {
				return err
			}
			c, err := a.client(cmd.Context())
			if err != nil {
				return err
			}
			var form api.Form
			form.Add("name", args[0])
			form.Add("description", description)
			form.Add("models", uids...)
			created, err := c.Send(cmd.Context(), http.MethodPost, "/collections", form)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintln(a.out, str(created, "uid"))
			return err
		},
	}
	cmd.Flags().StringVarP(&description, "description", "d", "", "description")
	return cmd
}

func newCollectionEditCmd(a *app) *cobra.Command {
	var name, description string
	var models []string
	cmd := &cobra.Command{
		Use:   "edit COLLECTION",
		Short: "Change a collection",
		Long:  "Change a collection. --model replaces the whole list of models; use 'add' and 'remove' for single ones.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			uid, err := api.ParseCollectionUID(args[0])
			if err != nil {
				return err
			}
			newName, newDescription := cmd.Flags().Changed("name"), cmd.Flags().Changed("description")
			if !newName && !newDescription && !cmd.Flags().Changed("model") {
				return errors.New("nothing to change; pass --name, --description or --model")
			}
			uids, err := modelUIDs(models)
			if err != nil {
				return err
			}
			if cmd.Flags().Changed("model") && len(uids) == 0 {
				return errEmptyList("model")
			}
			c, err := a.client(cmd.Context())
			if err != nil {
				return err
			}
			if err := c.RequireAuth(); err != nil {
				return err
			}
			if !newName {
				// The API requires the name in every update.
				col, err := c.Get(cmd.Context(), "/collections/"+uid, nil, nil)
				if err != nil {
					return err
				}
				name = str(col, "name")
			}
			form := api.Form{{Name: "name", Value: name}}
			if newDescription {
				form.Add("description", description)
			}
			form.Add("models", uids...)
			if _, err := c.Send(cmd.Context(), http.MethodPatch, "/collections/"+uid, form); err != nil {
				return err
			}
			a.log.Infof("Updated collection %s", uid)
			return nil
		},
	}
	cmd.Flags().StringVarP(&name, "name", "n", "", "new name")
	cmd.Flags().StringVarP(&description, "description", "d", "", "new description")
	cmd.Flags().StringSliceVar(&models, "model", nil, "model UID or URL (repeatable or comma-separated)")
	return cmd
}

func newCollectionAddCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "add COLLECTION MODEL...",
		Short: "Add models to a collection",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, uid, models, err := a.collectionArgs(cmd.Context(), args)
			if err != nil {
				return err
			}
			var form api.Form
			form.Add("models", models...)
			if _, err := c.Send(cmd.Context(), http.MethodPost, "/collections/"+uid+"/models", form); err != nil {
				return err
			}
			a.log.Infof("Added %d model(s) to %s", len(models), uid)
			return nil
		},
	}
}

func newCollectionRemoveCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "remove COLLECTION MODEL...",
		Short: "Remove models from a collection",
		Long:  "Remove models from a collection. The models themselves are not deleted.",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, uid, models, err := a.collectionArgs(cmd.Context(), args)
			if err != nil {
				return err
			}
			if err := c.Delete(cmd.Context(), "/collections/"+uid+"/models", url.Values{"models": models}); err != nil {
				return err
			}
			a.log.Infof("Removed %d model(s) from %s", len(models), uid)
			return nil
		},
	}
}

func (a *app) collectionArgs(ctx context.Context, args []string) (*api.Client, string, []string, error) {
	uid, err := api.ParseCollectionUID(args[0])
	if err != nil {
		return nil, "", nil, err
	}
	models, err := modelUIDs(args[1:])
	if err != nil {
		return nil, "", nil, err
	}
	c, err := a.client(ctx)
	return c, uid, models, err
}

func newCollectionDeleteCmd(a *app) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete COLLECTION",
		Short: "Delete a collection",
		Long:  "Delete a collection. The models in it are not deleted.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			uid, err := api.ParseCollectionUID(args[0])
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
			if err := a.confirm(cmd.Context(), yes, fmt.Sprintf("Permanently delete collection %s?", uid)); err != nil {
				return err
			}
			if err := c.Delete(cmd.Context(), "/collections/"+uid, nil); err != nil {
				return err
			}
			a.log.Infof("Deleted collection %s", uid)
			return nil
		},
	}
	yesFlag(cmd, &yes)
	return cmd
}
