package cli

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"github.com/spf13/cobra"

	"github.com/haturatu/sketchfab-cli/internal/api"
)

// membership returns a request that adds an item to one of the user's lists,
// or removes it.
func membership(add bool, path, field string) func(context.Context, *api.Client, string) error {
	return func(ctx context.Context, c *api.Client, uid string) error {
		if !add {
			return c.Delete(ctx, path+"/"+uid, nil)
		}
		_, err := c.Send(ctx, http.MethodPost, path, api.Form{{Name: field, Value: uid}})
		return err
	}
}

func resolveModel(_ context.Context, _ *api.Client, arg string) (string, error) {
	return api.ParseModelUID(arg)
}

func resolveCollection(_ context.Context, _ *api.Client, arg string) (string, error) {
	return api.ParseCollectionUID(arg)
}

func resolveUser(ctx context.Context, c *api.Client, arg string) (string, error) {
	name, err := api.ParseUser(arg)
	if err != nil {
		return "", err
	}
	return c.UserUID(ctx, name)
}

func newModelLikeCmd(a *app, like bool) *cobra.Command {
	apply := membership(like, "/me/likes", "model")
	if like {
		return a.eachCmd("like MODEL...", "Like models", "Liked", resolveModel, apply)
	}
	return a.eachCmd("unlike MODEL...", "Take back likes", "Unliked", resolveModel, apply)
}

func newCollectionSubscribeCmd(a *app, subscribe bool) *cobra.Command {
	apply := membership(subscribe, "/me/subscriptions", "collection")
	if subscribe {
		return a.eachCmd("subscribe COLLECTION...", "Subscribe to collections", "Subscribed to", resolveCollection, apply)
	}
	return a.eachCmd("unsubscribe COLLECTION...", "Unsubscribe from collections", "Unsubscribed from", resolveCollection, apply)
}

func newUserFollowCmd(a *app, follow bool) *cobra.Command {
	apply := membership(follow, "/me/followings", "toUser")
	if follow {
		return a.eachCmd("follow USER...", "Follow users", "Followed", resolveUser, apply)
	}
	return a.eachCmd("unfollow USER...", "Stop following users", "Unfollowed", resolveUser, apply)
}

func (a *app) printUsers(users []api.Object) error {
	return a.printColumns(users, col("USERNAME", "username"), col("NAME", "displayName"),
		col("MODELS", "modelCount"), col("FOLLOWERS", "followerCount"), col("URL", "profileUrl"))
}

// newUserRelationCmd lists followers or followings.
func newUserRelationCmd(a *app, use, short, relation string) *cobra.Command {
	return a.listCmd(listing{
		use: use + " [USER]", short: short, args: cobra.MaximumNArgs(1), public: true,
		flags: func(cmd *cobra.Command) { sortFlag(cmd, "dateJoined", "followerCount") },
		endpoint: func(cmd *cobra.Command, c *api.Client, args []string) (string, url.Values, error) {
			query := url.Values{}
			flagQuery(cmd, map[string]string{"sort": "sort_by"}, query)
			if len(args) == 0 {
				return "/me/" + relation, query, c.RequireAuth()
			}
			if len(query) > 0 {
				return "", nil, errors.New("--sort only works for your own account")
			}
			uid, err := resolveUser(cmd.Context(), c, args[0])
			return "/users/" + uid + "/" + relation, nil, err
		},
		print: a.printUsers,
	})
}

func newUserListCmd(a *app) *cobra.Command {
	return a.listCmd(listing{
		use: "list", short: "List all users of Sketchfab", public: true,
		long: "List all users of Sketchfab. Use 'sf search users' to filter by keyword, skill or location.",
		flags: func(cmd *cobra.Command) {
			enumFlag(cmd, new(string), "account", "account type: free, pro or biz", "free", "pro", "biz")
			sortFlag(cmd, "dateJoined", "followerCount", "modelCount")
		},
		endpoint: func(cmd *cobra.Command, _ *api.Client, _ []string) (string, url.Values, error) {
			query := url.Values{}
			flagQuery(cmd, map[string]string{"account": "account", "sort": "sort_by"}, query)
			return "/users", query, nil
		},
		print: a.printUsers,
	})
}

func newUserAccountCmd(a *app) *cobra.Command {
	var jf jsonFlags
	cmd := &cobra.Command{
		Use:   "account",
		Short: "Show the plan and limits of your account",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.client(cmd.Context())
			if err != nil {
				return err
			}
			if err := c.RequireAuth(); err != nil {
				return err
			}
			account, err := c.Get(cmd.Context(), "/me/account", nil, nil)
			if err != nil {
				return err
			}
			if jf.enabled(a) {
				return jf.printOne(a, account)
			}
			size := str(account, "uploadSizeLimit")
			if n, ok := account["uploadSizeLimit"].(float64); ok {
				size = humanBytes(int64(n))
			}
			return a.printFields([]field{
				{"Account", str(account, "account")},
				{"Billing cycle", str(account, "billingCycle")},
				{"Renews", date(str(account, "renewsAt"))},
				{"Joined", date(str(account, "joinedAt"))},
				{"Upload size limit", size},
				{"Private models", str(account, "privateModelsLimit", "count")},
				{"View-only models left", str(account, "viewOnlyLimit", "remaining")},
				{"Can protect models", str(account, "canProtectModels")},
			})
		},
	}
	jf.register(cmd)
	return cmd
}

func newUserAvatarCmd(a *app) *cobra.Command {
	var jf jsonFlags
	cmd := &cobra.Command{
		Use:   "avatar USER",
		Short: "List the avatar images of a user",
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
			avatar, _ := user["avatar"].(api.Object)
			return a.printImages(&jf, objects(avatar["images"]))
		},
	}
	jf.register(cmd)
	return cmd
}

func newCollectionThumbnailsCmd(a *app) *cobra.Command {
	var jf jsonFlags
	cmd := &cobra.Command{
		Use:   "thumbnails COLLECTION",
		Short: "List the thumbnail images of a collection",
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
			// The reference documents a list, but the API answers with an
			// object keyed by collection.
			res, err := c.Get(cmd.Context(), "/collections/thumbnails", url.Values{"uids": {uid}}, nil)
			if err != nil {
				return err
			}
			var images []api.Object
			for _, thumbnail := range objects(res[uid]) {
				images = append(images, objects(thumbnail["images"])...)
			}
			return a.printImages(&jf, images)
		},
	}
	jf.register(cmd)
	return cmd
}

func (a *app) printImages(jf *jsonFlags, images []api.Object) error {
	if jf.enabled(a) {
		return jf.printList(a, images)
	}
	return a.printColumns(images, col("WIDTH", "width"), col("HEIGHT", "height"), col("URL", "url"))
}
