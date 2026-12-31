package cli

import (
	"fmt"
	"net/http"

	"github.com/spf13/cobra"

	"github.com/haturatu/sketchfab-cli/internal/api"
)

// newModelExtraCmd manages the additional archive that buyers and downloaders
// receive next to the converted formats.
func newModelExtraCmd(a *app) *cobra.Command {
	cmd := group("extra", "Manage the extra archive of a model (paid plans)",
		newExtraViewCmd(a), newExtraUploadCmd(a), newExtraDeleteCmd(a))
	return cmd
}

func newExtraViewCmd(a *app) *cobra.Command {
	var jf jsonFlags
	cmd := &cobra.Command{
		Use:   "view MODEL",
		Short: "Show the extra archive",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, uid, err := a.ownModel(cmd, args[0])
			if err != nil {
				return err
			}
			extra, err := c.Get(cmd.Context(), "/models/"+uid+"/archives/extra/latest", nil, nil)
			if err != nil {
				return err
			}
			if jf.enabled(a) {
				return jf.printOne(a, extra)
			}
			return a.printFields([]field{
				{"Name", str(extra, "name")},
				{"UID", str(extra, "uid")},
				{"Status", str(extra, "status")},
				{"Size", str(extra, "size")},
				{"Files", str(extra, "metadata", "count")},
			})
		},
	}
	jf.register(cmd)
	return cmd
}

func newExtraUploadCmd(a *app) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "upload MODEL FILE",
		Short: "Add or replace the extra archive",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, uid, err := a.ownModel(cmd, args[0])
			if err != nil {
				return err
			}
			if err := a.confirm(cmd.Context(), yes, fmt.Sprintf("Set the extra archive of %s, replacing any existing one?", uid)); err != nil {
				return err
			}
			if _, err := a.sendAPIFile(cmd, c, http.MethodPost, "/models/"+uid+"/archives/extra", nil, "extraFile", args[1]); err != nil {
				return err
			}
			a.log.Infof("Uploaded the extra archive of %s", modelURL(uid))
			return nil
		},
	}
	yesFlag(cmd, &yes)
	return cmd
}

func newExtraDeleteCmd(a *app) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete MODEL",
		Short: "Delete the extra archive",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, uid, err := a.ownModel(cmd, args[0])
			if err != nil {
				return err
			}
			if err := a.confirm(cmd.Context(), yes, fmt.Sprintf("Permanently delete the extra archive of %s?", uid)); err != nil {
				return err
			}
			if err := c.Delete(cmd.Context(), "/models/"+uid+"/archives/extra/latest", nil); err != nil {
				return err
			}
			a.log.Infof("Deleted the extra archive of %s", uid)
			return nil
		},
	}
	yesFlag(cmd, &yes)
	return cmd
}

// ownModel prepares an operation that only the owner of a model can perform.
func (a *app) ownModel(cmd *cobra.Command, arg string) (*api.Client, string, error) {
	uid, err := api.ParseModelUID(arg)
	if err != nil {
		return nil, "", err
	}
	c, err := a.client(cmd.Context())
	if err != nil {
		return nil, "", err
	}
	return c, uid, c.RequireAuth()
}
