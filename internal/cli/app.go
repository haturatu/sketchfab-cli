// Package cli implements the sf command tree.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/haturatu/sketchfab-cli/internal/api"
	"github.com/haturatu/sketchfab-cli/internal/auth"
	"github.com/haturatu/sketchfab-cli/internal/config"
	"github.com/haturatu/sketchfab-cli/internal/logging"
	"github.com/haturatu/sketchfab-cli/internal/output"
	"github.com/haturatu/sketchfab-cli/internal/version"
)

// Exit codes, modelled on gh.
const (
	exitOK        = 0
	exitError     = 1
	exitCancel    = 2
	exitAuth      = 4
	exitInterrupt = 130
	exitTerminate = 143
)

var (
	errCancelled = errors.New("cancelled")
	errExpired   = fmt.Errorf("the OAuth login has expired; run 'sf auth login --web': %w", api.ErrNoCredentials)
)

// app carries what commands share.
type app struct {
	in  io.Reader
	out io.Writer
	err io.Writer

	inTTY, outTTY, errTTY bool
	color                 bool

	// org is the value of --org on commands that can act on an organization.
	org string

	cfg     *config.Config
	log     *logging.Logger
	openURL func(string) error
	// baseURL replaces the API root in tests.
	baseURL  string
	oauthURL string
	// pollInterval is the first delay between processing checks.
	pollInterval time.Duration
}

func newApp() *app {
	a := &app{
		in:      os.Stdin,
		out:     os.Stdout,
		err:     os.Stderr,
		inTTY:   term.IsTerminal(int(os.Stdin.Fd())),
		outTTY:  term.IsTerminal(int(os.Stdout.Fd())),
		errTTY:  term.IsTerminal(int(os.Stderr.Fd())),
		cfg:     config.Default(),
		openURL: openBrowser,

		oauthURL:     auth.DefaultOAuthURL,
		pollInterval: 2 * time.Second,
	}
	a.color = os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb"
	a.log = &logging.Logger{Out: a.out, Err: a.err, Color: a.color && a.errTTY}
	return a
}

// Main runs sf and returns its exit code.
func Main() int {
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	go func() {
		sig := <-signals
		// A second signal kills the process immediately.
		signal.Stop(signals)
		cancel(signalError{sig})
	}()
	return newApp().run(ctx, os.Args[1:])
}

type signalError struct{ os.Signal }

func (e signalError) Error() string { return "received " + e.String() }

func (a *app) run(ctx context.Context, args []string) int {
	root := newRoot(a)
	root.SetArgs(args)
	err := root.ExecuteContext(ctx)
	if err == nil {
		return exitOK
	}
	var sig signalError
	if errors.As(context.Cause(ctx), &sig) {
		fmt.Fprintln(a.err)
		if sig.Signal == syscall.SIGTERM {
			return exitTerminate
		}
		return exitInterrupt
	}
	a.log.Errorf("%s", output.CleanText(err.Error()))
	switch {
	case errors.Is(err, errCancelled), errors.Is(err, auth.ErrDenied):
		return exitCancel
	case api.IsAuth(err):
		return exitAuth
	}
	return exitError
}

// NewRootCommand returns the command tree for documentation generators.
func NewRootCommand() *cobra.Command { return newRoot(newApp()) }

func newRoot(a *app) *cobra.Command {
	root := &cobra.Command{
		Use:   "sf",
		Short: "Work with Sketchfab from the command line",
		Long: `Search, download, upload and manage Sketchfab models.

Data goes to stdout; warnings, errors and progress go to stderr. When stdout is
not a terminal, tables become tab-separated values without a header.

Exit codes: 0 success, 1 error, 2 cancelled, 4 authentication required,
130 interrupted.`,
		Example: `  sf auth login
  sf search models "human hand" --downloadable --license cc0
  sf model download MODEL_UID --format glb
  sf model upload model.glb --name "My model" --wait`,
		Version:       version.String(),
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := config.Load()
			if err != nil {
				return err
			}
			a.cfg = cfg
			return nil
		},
	}
	root.SetIn(a.in)
	root.SetOut(a.out)
	root.SetErr(a.err)
	root.SetVersionTemplate("sf {{.Version}}\n")
	root.PersistentFlags().BoolVar(&a.log.Debug, "debug", false, "log API requests to stdout")
	root.AddCommand(
		newAuthCmd(a),
		newModelCmd(a),
		newSearchCmd(a),
		newCollectionCmd(a),
		newCommentCmd(a),
		newUserCmd(a),
		newOrgCmd(a),
		newAssetCmd(a),
		newCategoryCmd(a),
		newTagCmd(a),
		newSkillCmd(a),
		newLicenseCmd(a),
		newAPICmd(a),
		newConfigCmd(a),
		newCacheCmd(a),
		newVersionCmd(a),
	)
	return root
}

func newVersionCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the version",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			_, err := fmt.Fprintf(a.out, "sf %s %s/%s\n", version.String(), runtime.GOOS, runtime.GOARCH)
			return err
		},
	}
}

// group returns a command that only holds subcommands.
func group(use, short string, children ...*cobra.Command) *cobra.Command {
	cmd := &cobra.Command{
		Use:   use,
		Short: short,
		// Without this, cobra prints help and succeeds on a mistyped action.
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(children...)
	return cmd
}

func (a *app) clientWith(cred api.Credential) *api.Client {
	c := api.New(cred, "sf-cli/"+version.String())
	c.Debugf = a.log.Debugf
	if a.baseURL != "" {
		c.BaseURL = a.baseURL
	}
	return c
}

// client returns a client with the best available credential, if any. Public
// endpoints work without one.
func (a *app) client(ctx context.Context) (*api.Client, error) {
	cred, _, err := a.credential(ctx)
	if err != nil && !errors.Is(err, auth.ErrNotFound) {
		return nil, err
	}
	c := a.clientWith(cred)
	if a.org != "" {
		path, err := api.OrgPath(a.org)
		if err != nil {
			return nil, err
		}
		c.ModelsPath = path + "/models"
		return c, c.RequireAuth()
	}
	return c, nil
}

func (a *app) orgFlag(cmd *cobra.Command, usage string) {
	cmd.Flags().StringVar(&a.org, "org", "", usage+" (`name`, UID or URL)")
}

const orgModelUsage = "the model belongs to this organization"

// credential resolves the environment first, then the active account. OAuth
// logins that are close to expiry are renewed on the way.
func (a *app) credential(ctx context.Context) (api.Credential, string, error) {
	if cred, env := auth.FromEnv(); env != "" {
		return cred, env, nil
	}
	user := a.cfg.ActiveUser
	if user == "" {
		return api.Credential{}, "", auth.ErrNotFound
	}
	cred, source, err := auth.Load(user)
	if err != nil {
		a.log.Debugf("credential of %s: %v", user, err)
		return cred, source, err
	}
	now := time.Now().Unix()
	if cred.ExpiresAt != 0 && now >= cred.ExpiresAt {
		return cred, source, errExpired
	}
	if cred.RefreshToken == "" || cred.RenewAt == 0 || now < cred.RenewAt {
		return cred, source, nil
	}
	fresh, err := a.renew(ctx, user, cred, source)
	if err != nil {
		if ctx.Err() != nil {
			return cred, source, ctx.Err()
		}
		a.log.Warnf("cannot renew the login of %s: %v", user, err)
	}
	return fresh, source, nil
}

// renew exchanges and stores the refresh token. On failure it returns the
// credential that is still worth trying.
func (a *app) renew(ctx context.Context, user string, cred api.Credential, source string) (api.Credential, error) {
	fresh, err := auth.Refresh(ctx, a.oauthURL, cred)
	if err != nil {
		// A parallel sf process may have used the refresh token first.
		if stored, _, loadErr := auth.Load(user); loadErr == nil && stored.Token != cred.Token {
			return stored, nil
		}
		return cred, err
	}
	a.log.Debugf("renewed the login of %s", user)
	if err := auth.Update(user, fresh, source); err != nil {
		return fresh, fmt.Errorf("the new token could not be saved, so log in again with 'sf auth login --web': %w", err)
	}
	return fresh, nil
}

func openBrowser(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("open %s: %w", url, err)
	}
	return nil
}
