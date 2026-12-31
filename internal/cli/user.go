package cli

import (
	"github.com/spf13/cobra"

	"github.com/haturatu/sketchfab-cli/internal/api"
)

func newUserCmd(a *app) *cobra.Command {
	return group("user", "Show and follow users and edit your profile",
		newUserListCmd(a), newUserViewCmd(a), newUserMeCmd(a), newUserAccountCmd(a), newUserEditCmd(a), newUserAvatarCmd(a),
		newUserFollowCmd(a, true), newUserFollowCmd(a, false),
		newUserRelationCmd(a, "followers", "List your followers, or those of a user", "followers"),
		newUserRelationCmd(a, "following", "List the users that you or another user follow", "followings"))
}

func newUserViewCmd(a *app) *cobra.Command {
	var jf jsonFlags
	var web bool
	cmd := &cobra.Command{
		Use:   "view USER",
		Short: "Show a user",
		Long:  "Show a user. USER is a username, a UID or a profile URL.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name, err := api.ParseUser(args[0])
			if err != nil {
				return err
			}
			c, err := a.client(cmd.Context())
			if err != nil {
				return err
			}
			user, err := c.User(cmd.Context(), name)
			if err != nil {
				return err
			}
			if web {
				return a.openURL("https://sketchfab.com/" + str(user, "username"))
			}
			return a.printUser(&jf, user)
		},
	}
	jf.register(cmd)
	cmd.Flags().BoolVarP(&web, "web", "w", false, "open the profile in a browser")
	return cmd
}

func newUserMeCmd(a *app) *cobra.Command {
	var jf jsonFlags
	cmd := &cobra.Command{
		Use:   "me",
		Short: "Show your own profile",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.client(cmd.Context())
			if err != nil {
				return err
			}
			me, err := c.Me(cmd.Context())
			if err != nil {
				return err
			}
			// The API echoes the token; keep it out of logs and pipelines.
			delete(me, "apiToken")
			return a.printUser(&jf, me)
		},
	}
	jf.register(cmd)
	return cmd
}

func (a *app) printUser(jf *jsonFlags, u api.Object) error {
	if jf.enabled(a) {
		return jf.printOne(a, u)
	}
	return a.printFields([]field{
		{"Username", str(u, "username")},
		{"Name", str(u, "displayName")},
		{"UID", str(u, "uid")},
		{"Account", str(u, "account")},
		{"Tagline", str(u, "tagline")},
		{"Models", str(u, "modelCount")},
		{"Collections", str(u, "collectionCount")},
		{"Followers", str(u, "followerCount")},
		{"Joined", date(str(u, "dateJoined"))},
		{"Website", str(u, "website")},
		{"URL", str(u, "profileUrl")},
	})
}
