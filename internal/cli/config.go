package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/spf13/cobra"

	"github.com/haturatu/sketchfab-cli/internal/config"
	"github.com/haturatu/sketchfab-cli/internal/output"
)

// knownUsers reads the config directly because completion skips the pre-run hook.
func (a *app) knownUsers() []string {
	cfg, err := config.Load()
	if err != nil {
		return nil
	}
	return cfg.Users
}

func newConfigCmd(a *app) *cobra.Command {
	completeKeys := func(_ *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
		if len(args) > 0 {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		return config.Keys, cobra.ShellCompDirectiveNoFileComp
	}
	cmd := group("config", "Manage settings",
		&cobra.Command{
			Use:               "get KEY",
			Short:             "Print a setting",
			Args:              cobra.ExactArgs(1),
			ValidArgsFunction: completeKeys,
			RunE: func(_ *cobra.Command, args []string) error {
				v, err := a.cfg.Get(args[0])
				if err != nil {
					return err
				}
				_, err = fmt.Fprintln(a.out, v)
				return err
			},
		},
		&cobra.Command{
			Use:               "set KEY VALUE",
			Short:             "Change a setting",
			Example:           "  sf config set download_format gltf\n  sf config set upload.draft false",
			Args:              cobra.ExactArgs(2),
			ValidArgsFunction: completeKeys,
			RunE: func(_ *cobra.Command, args []string) error {
				if err := a.cfg.Set(args[0], args[1]); err != nil {
					return err
				}
				return a.cfg.Save()
			},
		},
		&cobra.Command{
			Use:   "list",
			Short: "Print all settings",
			Args:  cobra.NoArgs,
			RunE: func(*cobra.Command, []string) error {
				t := output.Table{Header: []string{"KEY", "VALUE"}}
				for _, k := range config.Keys {
					v, err := a.cfg.Get(k)
					if err != nil {
						return err
					}
					t.Add(k, v)
				}
				return a.printTable(&t)
			},
		},
	)
	cmd.Long = `Manage settings in ~/.config/sf/config.json.

  output           table or json (default table)
  prompt           ask questions on a terminal (default true)
  download_format  glb, gltf, usdz or source (default glb)
  cache            keep downloaded archives in ~/.cache/sf (default false)
  upload.draft     upload as unpublished drafts (default true)
  oauth.client_id     client ID of your registered OAuth application
  oauth.redirect_uri  its redirect URI (default http://127.0.0.1:8723/callback)`
	return cmd
}

func newCacheCmd(a *app) *cobra.Command {
	return group("cache", "Manage the download cache",
		&cobra.Command{
			Use:   "path",
			Short: "Print the cache directory",
			Args:  cobra.NoArgs,
			RunE: func(*cobra.Command, []string) error {
				dir, err := downloadCacheDir()
				if err != nil {
					return err
				}
				_, err = fmt.Fprintln(a.out, dir)
				return err
			},
		},
		&cobra.Command{
			Use:   "clear",
			Short: "Delete cached archives",
			Args:  cobra.NoArgs,
			RunE: func(*cobra.Command, []string) error {
				dir, err := downloadCacheDir()
				if err != nil {
					return err
				}
				return os.RemoveAll(dir)
			},
		},
	)
}

func downloadCacheDir() (string, error) {
	dir, err := config.CacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "downloads"), nil
}

// enumFlag registers a string flag limited to fixed values.
func enumFlag(cmd *cobra.Command, dst *string, name, usage string, values ...string) {
	cmd.Flags().Var(&enumValue{dst, values}, name, usage)
	_ = cmd.RegisterFlagCompletionFunc(name, cobra.FixedCompletions(values, cobra.ShellCompDirectiveNoFileComp))
}

type enumValue struct {
	dst     *string
	allowed []string
}

func (e *enumValue) String() string {
	if e.dst == nil {
		return ""
	}
	return *e.dst
}
func (e *enumValue) Type() string { return "string" }
func (e *enumValue) Set(s string) error {
	if !slices.Contains(e.allowed, s) {
		return fmt.Errorf("must be one of %v", e.allowed)
	}
	*e.dst = s
	return nil
}
