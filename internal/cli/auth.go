package cli

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/haturatu/sketchfab-cli/internal/api"
	"github.com/haturatu/sketchfab-cli/internal/auth"
	"github.com/haturatu/sketchfab-cli/internal/output"
)

func newAuthCmd(a *app) *cobra.Command {
	return group("auth", "Log in and manage accounts",
		newAuthLoginCmd(a), newAuthLogoutCmd(a), newAuthStatusCmd(a), newAuthSwitchCmd(a), newAuthTokenCmd(a))
}

func newAuthLoginCmd(a *app) *cobra.Command {
	var withToken, oauth, insecure bool
	cmd := &cobra.Command{
		Use:   "login",
		Short: "Log in with an API token",
		Long: `Verify a token and store it in the OS keyring.

Find your API token at https://sketchfab.com/settings/password. In CI, skip this
command and set SKETCHFAB_API_TOKEN instead.

If no keyring is available, the token can be kept in ~/.config/sf/auth.json with
mode 0600. That needs your consent: answer the prompt or pass --insecure-storage.`,
		Example: `  sf auth login
  sf auth login --with-token < token.txt`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			var token string
			var err error
			if withToken {
				token, err = a.readTextFile("-")
				token = strings.TrimSpace(token)
			} else {
				if !a.canPrompt() {
					return errors.New("no terminal to prompt on; pipe the token to 'sf auth login --with-token'")
				}
				fmt.Fprintln(a.err, "Find your API token at https://sketchfab.com/settings/password")
				token, err = a.promptSecret(ctx, "Token: ")
			}
			if err != nil {
				return err
			}
			if token == "" || strings.ContainsAny(token, " \t\r\n") {
				return errors.New("the token is empty or contains spaces")
			}
			cred := api.Credential{Token: token, Scheme: "Token"}
			if oauth {
				cred.Scheme = "Bearer"
			}
			me, err := a.clientWith(cred).Me(ctx)
			if err != nil {
				return err
			}
			user := str(me, "username")
			if user == "" {
				return errors.New("the API did not return a username")
			}

			where := "the OS keyring"
			if !insecure {
				if err := auth.SaveKeyring(user, cred); err != nil {
					a.log.Warnf("cannot use the OS keyring: %v", err)
					if !a.canPrompt() {
						return errors.New("token not saved; pass --insecure-storage to store it in a plain-text file")
					}
					if err := a.confirm(ctx, false, "Store the token in a plain-text file readable only by you?"); err != nil {
						return err
					}
					insecure = true
				}
			}
			if insecure {
				if where, err = auth.SaveFile(user, cred); err != nil {
					return err
				}
			}
			a.cfg.AddUser(user)
			if err := a.cfg.Save(); err != nil {
				return err
			}
			a.log.Infof("Logged in as %s; token stored in %s", user, where)
			if _, env := auth.FromEnv(); env != "" {
				a.log.Warnf("%s is set and overrides the stored token", env)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&withToken, "with-token", false, "read the token from stdin")
	cmd.Flags().BoolVar(&oauth, "oauth", false, "treat the token as an OAuth 2.0 access token")
	cmd.Flags().BoolVar(&insecure, "insecure-storage", false, "store the token in a plain-text file instead of the keyring")
	return cmd
}

func newAuthLogoutCmd(a *app) *cobra.Command {
	var user string
	cmd := &cobra.Command{
		Use:   "logout",
		Short: "Remove a stored token",
		Long:  "Remove a stored token from this machine. The token itself stays valid on Sketchfab.",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			if user == "" {
				user = a.cfg.ActiveUser
			}
			if user == "" {
				return api.ErrNoCredentials
			}
			if !slices.Contains(a.cfg.Users, user) {
				return fmt.Errorf("no account named %q", user)
			}
			if err := auth.Delete(user); err != nil {
				return err
			}
			a.cfg.RemoveUser(user)
			if err := a.cfg.Save(); err != nil {
				return err
			}
			a.log.Infof("Logged out of %s", user)
			if a.cfg.ActiveUser != "" {
				a.log.Infof("Active account: %s", a.cfg.ActiveUser)
			}
			return nil
		},
	}
	userFlag(a, cmd, &user, "account to log out of (default: the active account)")
	return cmd
}

func newAuthStatusCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show accounts and check the active token",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			t := output.Table{Header: []string{"USER", "ACTIVE", "SOURCE", "STATUS"}}
			cred, source, err := a.credential()
			_, env := auth.FromEnv()
			switch {
			case err != nil && !errors.Is(err, auth.ErrNotFound):
				return err
			case err != nil && a.cfg.ActiveUser == "":
				return api.ErrNoCredentials
			}
			var checkErr error
			if err != nil {
				checkErr = fmt.Errorf("%w: the token of %s is missing", api.ErrNoCredentials, a.cfg.ActiveUser)
				t.Add(a.cfg.ActiveUser, "yes", "-", "missing token")
			} else {
				me, err := a.clientWith(cred).Me(cmd.Context())
				user, status := str(me, "username"), "ok"
				if err != nil {
					checkErr = err
					user, status = a.cfg.ActiveUser, "check failed"
					if env != "" {
						user = "?"
					}
				}
				t.Add(user, "yes", source, status)
			}
			for _, u := range a.cfg.Users {
				if env == "" && u == a.cfg.ActiveUser {
					continue
				}
				t.Add(u, "no", "stored", "not checked")
			}
			if err := a.printTable(&t); err != nil {
				return err
			}
			return checkErr
		},
	}
}

func newAuthSwitchCmd(a *app) *cobra.Command {
	var user string
	cmd := &cobra.Command{
		Use:   "switch",
		Short: "Change the active account",
		Long:  "Change the active account. With exactly two accounts, --user can be omitted.",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			if user == "" {
				if len(a.cfg.Users) != 2 {
					return fmt.Errorf("choose an account with --user (known: %s)", strings.Join(a.cfg.Users, ", "))
				}
				user = a.cfg.Users[0]
				if user == a.cfg.ActiveUser {
					user = a.cfg.Users[1]
				}
			}
			if !slices.Contains(a.cfg.Users, user) {
				return fmt.Errorf("no account named %q; run 'sf auth login'", user)
			}
			a.cfg.ActiveUser = user
			if err := a.cfg.Save(); err != nil {
				return err
			}
			a.log.Infof("Active account: %s", user)
			if _, env := auth.FromEnv(); env != "" {
				a.log.Warnf("%s is set and overrides the stored token", env)
			}
			return nil
		},
	}
	userFlag(a, cmd, &user, "account to activate")
	return cmd
}

func newAuthTokenCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "token",
		Short: "Print the active token",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			cred, _, err := a.credential()
			if errors.Is(err, auth.ErrNotFound) {
				return api.ErrNoCredentials
			}
			if err != nil {
				return err
			}
			_, err = fmt.Fprintln(a.out, cred.Token)
			return err
		},
	}
}

func userFlag(a *app, cmd *cobra.Command, user *string, usage string) {
	cmd.Flags().StringVarP(user, "user", "u", "", usage)
	_ = cmd.RegisterFlagCompletionFunc("user", func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
		return a.knownUsers(), cobra.ShellCompDirectiveNoFileComp
	})
}
