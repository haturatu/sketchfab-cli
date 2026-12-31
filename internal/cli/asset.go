package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"path"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/haturatu/sketchfab-cli/internal/api"
	"github.com/haturatu/sketchfab-cli/internal/output"
)

// assetKinds maps each reusable asset type to its endpoint and upload field.
var assetKinds = map[string]struct{ path, field string }{
	"background":  {"/me/backgrounds", "image"},
	"environment": {"/me/environments", "environmentFile"},
	"matcap":      {"/me/matcaps", "image"},
}

func newAssetCmd(a *app) *cobra.Command {
	cmd := group("asset", "Manage your backgrounds, environments and matcaps",
		newAssetListCmd(a), newAssetCreateCmd(a), newAssetRenameCmd(a), newAssetDeleteCmd(a))
	cmd.Long = `Manage the backgrounds, environments and matcaps of your account. Most
operations require a paid plan.

KIND is background, environment or matcap. Use the UID of a background or
environment with 'sf model edit --background-image' or
'--background-environment'.`
	return cmd
}

func assetPath(kind string) (string, error) {
	k, ok := assetKinds[kind]
	if !ok {
		return "", fmt.Errorf("unknown asset kind %q; use %s", kind, strings.Join(slices.Sorted(maps.Keys(assetKinds)), ", "))
	}
	return k.path, nil
}

func completeKind(_ *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveDefault
	}
	return slices.Sorted(maps.Keys(assetKinds)), cobra.ShellCompDirectiveNoFileComp
}

func newAssetListCmd(a *app) *cobra.Command {
	var jf jsonFlags
	var limit int
	cmd := &cobra.Command{
		Use:               "list KIND",
		Short:             "List assets",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeKind,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := checkLimit(limit); err != nil {
				return err
			}
			endpoint, err := assetPath(args[0])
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
			items, err := c.List(cmd.Context(), endpoint, nil, limit)
			if err != nil {
				return err
			}
			for _, item := range items {
				// Backgrounds are documented with a uri but no uid.
				if uri := str(item, "uri"); str(item, "uid") == "" && uri != "" {
					item["uid"] = path.Base(uri)
				}
			}
			if jf.enabled(a) {
				return jf.printList(a, items)
			}
			t := output.Table{Header: []string{"UID", "NAME", "DEFAULT", "CREATED"}}
			for _, item := range items {
				t.Add(str(item, "uid"), str(item, "name"), str(item, "isDefault"), date(str(item, "createdAt")))
			}
			return a.printTable(&t)
		},
	}
	jf.register(cmd)
	limitFlag(cmd, &limit)
	return cmd
}

func newAssetCreateCmd(a *app) *cobra.Command {
	var name string
	cmd := &cobra.Command{
		Use:               "create KIND FILE",
		Short:             "Upload an asset and print its UID",
		Long:              "Upload an asset and print its UID. Backgrounds and matcaps are JPG or PNG images of up to 4 MB. Environments need --name.",
		Args:              cobra.ExactArgs(2),
		ValidArgsFunction: completeKind,
		RunE: func(cmd *cobra.Command, args []string) error {
			endpoint, err := assetPath(args[0])
			if err != nil {
				return err
			}
			var form api.Form
			if args[0] == "environment" {
				if name == "" {
					return errors.New("an environment needs --name")
				}
				form.Add("name", name)
			} else if name != "" {
				return errors.New("--name only applies to environments")
			}
			c, err := a.client(cmd.Context())
			if err != nil {
				return err
			}
			res, err := a.sendAPIFile(cmd, c, http.MethodPost, endpoint, form, assetKinds[args[0]].field, args[1])
			if err != nil {
				return err
			}
			var created api.Object
			if err := json.Unmarshal(res.Body, &created); err != nil {
				return fmt.Errorf("decode API response: %w", err)
			}
			_, err = fmt.Fprintln(a.out, str(created, "uid"))
			return err
		},
	}
	cmd.Flags().StringVarP(&name, "name", "n", "", "environment name")
	return cmd
}

func newAssetRenameCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "rename environment UID NAME",
		Short: "Rename an environment",
		Long:  "Rename an environment. The API does not support renaming backgrounds and matcaps.",
		Args:  cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			if args[0] != "environment" {
				return errors.New("only environments can be renamed")
			}
			target, err := assetTarget(args)
			if err != nil {
				return err
			}
			c, err := a.client(cmd.Context())
			if err != nil {
				return err
			}
			if _, err := c.Send(cmd.Context(), http.MethodPatch, target, api.Form{{Name: "name", Value: args[2]}}); err != nil {
				return err
			}
			a.log.Infof("Renamed environment %s", args[1])
			return nil
		},
	}
}

func newAssetDeleteCmd(a *app) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:               "delete KIND UID",
		Short:             "Delete an asset",
		Args:              cobra.ExactArgs(2),
		ValidArgsFunction: completeKind,
		RunE: func(cmd *cobra.Command, args []string) error {
			target, err := assetTarget(args)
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
			if err := a.confirm(cmd.Context(), yes, fmt.Sprintf("Permanently delete %s %s?", args[0], args[1])); err != nil {
				return err
			}
			if err := c.Delete(cmd.Context(), target, nil); err != nil {
				return err
			}
			a.log.Infof("Deleted %s %s", args[0], args[1])
			return nil
		},
	}
	yesFlag(cmd, &yes)
	return cmd
}

// assetTarget builds the endpoint of one asset from KIND and UID arguments.
func assetTarget(args []string) (string, error) {
	endpoint, err := assetPath(args[0])
	if err != nil {
		return "", err
	}
	if !refPattern.MatchString(args[1]) {
		return "", fmt.Errorf("%q is not an asset UID", args[1])
	}
	return endpoint + "/" + args[1], nil
}
