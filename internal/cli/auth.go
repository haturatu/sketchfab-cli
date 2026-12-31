package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/haturatu/sketchfab-cli/internal/api"
	"github.com/haturatu/sketchfab-cli/internal/auth"
	"github.com/haturatu/sketchfab-cli/internal/output"
)

func newAuthCmd(a *app) *cobra.Command {
	return group("auth", "Log in and manage accounts",
		newAuthLoginCmd(a), newAuthLogoutCmd(a), newAuthStatusCmd(a), newAuthSwitchCmd(a),
		newAuthRefreshCmd(a), newAuthTokenCmd(a))
}

func newAuthLoginCmd(a *app) *cobra.Command {
	var withToken, oauth, insecure bool
	var web webLogin
	cmd := &cobra.Command{
		Use:   "login",
		Short: "Log in with an API token or a browser",
		Long: `Log in and store the credential in the OS keyring.

By default, sf asks for the API token shown at
https://sketchfab.com/settings/password. In CI, skip this command and set
SKETCHFAB_API_TOKEN instead.

With --web, you log in through the browser with OAuth 2.0. Sketchfab requires a
registered application for this: ask Sketchfab for a client ID and secret with
the "Authorization Code" grant type and the redirect URI
http://127.0.0.1:8723/callback. The secret is read from SKETCHFAB_CLIENT_SECRET
or asked for once, then stored with the token. The login is renewed
automatically while you keep using sf.

If no keyring is available, the credential can be kept in ~/.config/sf/auth.json
with mode 0600. That needs your consent: answer the prompt or pass
--insecure-storage.`,
		Example: `  sf auth login
  sf auth login --with-token < token.txt
  sf auth login --web --client-id CLIENT_ID`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			var cred api.Credential
			var err error
			if web.enabled {
				cred, err = web.run(ctx, a)
			} else {
				cred, err = a.readToken(ctx, withToken)
				if oauth {
					cred.Scheme = "Bearer"
				}
			}
			if err != nil {
				return err
			}
			return a.saveLogin(ctx, cred, insecure)
		},
	}
	fl := cmd.Flags()
	fl.BoolVar(&withToken, "with-token", false, "read the token from stdin")
	fl.BoolVar(&oauth, "oauth", false, "treat the token as an OAuth 2.0 access token")
	fl.BoolVar(&insecure, "insecure-storage", false, "store the credential in a plain-text file instead of the keyring")
	fl.BoolVarP(&web.enabled, "web", "w", false, "log in through the browser with OAuth 2.0")
	fl.BoolVar(&web.noBrowser, "no-browser", false, "with --web, only print the login URL")
	fl.StringVar(&web.clientID, "client-id", "", "OAuth client `id` (default from "+auth.EnvClientID+" or config)")
	fl.StringVar(&web.redirectURI, "redirect-uri", "", "registered loopback redirect `uri` (default from config)")
	fl.DurationVar(&web.timeout, "timeout", 5*time.Minute, "with --web, give up waiting for the browser after this long")
	cmd.MarkFlagsMutuallyExclusive("web", "with-token")
	cmd.MarkFlagsMutuallyExclusive("web", "oauth")
	return cmd
}

func (a *app) readToken(ctx context.Context, stdin bool) (api.Credential, error) {
	var token string
	var err error
	if stdin {
		token, err = a.readTextFile("-")
		token = strings.TrimSpace(token)
	} else {
		if !a.canPrompt() {
			return api.Credential{}, errors.New("no terminal to prompt on; pipe the token to 'sf auth login --with-token'")
		}
		fmt.Fprintln(a.err, "Find your API token at https://sketchfab.com/settings/password")
		token, err = a.promptSecret(ctx, "Token: ")
	}
	if err != nil {
		return api.Credential{}, err
	}
	if token == "" || strings.ContainsAny(token, " \t\r\n") {
		return api.Credential{}, errors.New("the token is empty or contains spaces")
	}
	return api.Credential{Token: token, Scheme: "Token"}, nil
}

// saveLogin checks a credential and makes its account the active one.
func (a *app) saveLogin(ctx context.Context, cred api.Credential, insecure bool) error {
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
}

// webLogin holds the options of the OAuth browser login.
type webLogin struct {
	enabled, noBrowser    bool
	clientID, redirectURI string
	timeout               time.Duration
}

func (w *webLogin) run(ctx context.Context, a *app) (api.Credential, error) {
	var none api.Credential
	id := cmp.Or(w.clientID, os.Getenv(auth.EnvClientID), a.cfg.OAuth.ClientID)
	if id == "" {
		return none, fmt.Errorf("no OAuth client ID; pass --client-id or set %s (see 'sf auth login --help')", auth.EnvClientID)
	}
	secret, err := a.clientSecret(ctx, id)
	if err != nil {
		return none, err
	}
	o := auth.OAuth{
		BaseURL: a.oauthURL, ClientID: id, ClientSecret: secret,
		RedirectURI: cmp.Or(w.redirectURI, a.cfg.OAuth.RedirectURI),
	}
	waitCtx, cancel := context.WithTimeout(ctx, w.timeout)
	defer cancel()
	cred, err := o.Login(waitCtx, func(link string) {
		fmt.Fprintf(a.err, "Log in at this address:\n%s\n", link)
		if w.noBrowser {
			return
		}
		// Some browsers stay in the foreground, so do not wait for them.
		go func() {
			if err := a.openURL(link); err != nil {
				a.log.Debugf("%v", err)
			}
		}()
	})
	if err != nil {
		if ctx.Err() == nil && waitCtx.Err() != nil {
			err = fmt.Errorf("no login within %s", w.timeout)
		}
		return none, err
	}
	// Saved together with the account, so that the next login needs no options.
	a.cfg.OAuth.ClientID, a.cfg.OAuth.RedirectURI = id, o.RedirectURI
	return cred, nil
}

// clientSecret looks in the environment and earlier logins before asking.
func (a *app) clientSecret(ctx context.Context, id string) (string, error) {
	if s := os.Getenv(auth.EnvClientSecret); s != "" {
		return s, nil
	}
	for _, user := range a.cfg.Users {
		if cred, _, err := auth.Load(user); err == nil && cred.ClientID == id && cred.ClientSecret != "" {
			return cred.ClientSecret, nil
		}
	}
	if !a.canPrompt() {
		return "", fmt.Errorf("no OAuth client secret; set %s", auth.EnvClientSecret)
	}
	s, err := a.promptSecret(ctx, "Client secret: ")
	if err == nil && s == "" {
		err = errors.New("the client secret is empty")
	}
	return s, err
}

func newAuthRefreshCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "refresh",
		Short: "Renew the active OAuth login now",
		Long:  "Renew the active OAuth login now. This normally happens automatically before the login expires.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			user := a.cfg.ActiveUser
			if user == "" {
				return api.ErrNoCredentials
			}
			cred, source, err := auth.Load(user)
			if err != nil {
				return err
			}
			if cred, err = a.renew(cmd.Context(), user, cred, source); err != nil {
				return err
			}
			a.log.Infof("Renewed the login of %s%s", user, expiry(cred))
			return nil
		},
	}
}

// expiry describes when an OAuth login ends, or returns "".
func expiry(cred api.Credential) string {
	if cred.ExpiresAt == 0 {
		return ""
	}
	return ", expires " + time.Unix(cred.ExpiresAt, 0).Format(time.DateOnly)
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
			cred, source, err := a.credential(cmd.Context())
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
				user, status := str(me, "username"), "ok"+expiry(cred)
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
		RunE: func(cmd *cobra.Command, _ []string) error {
			cred, _, err := a.credential(cmd.Context())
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
