package cli

import (
	"context"
	"net/url"

	"github.com/spf13/cobra"

	"github.com/haturatu/sketchfab-cli/internal/api"
	"github.com/haturatu/sketchfab-cli/internal/output"
)

// listing describes a command that prints one paginated endpoint.
type listing struct {
	use, short, long, example string
	args                      cobra.PositionalArgs
	flags                     func(*cobra.Command)
	// public lists work without logging in.
	public bool
	// endpoint chooses the path and query from the arguments and flags.
	endpoint func(cmd *cobra.Command, c *api.Client, args []string) (string, url.Values, error)
	print    func([]api.Object) error
}

func (a *app) listCmd(l listing) *cobra.Command {
	var jf jsonFlags
	var limit int
	cmd := &cobra.Command{
		Use: l.use, Short: l.short, Long: l.long, Example: l.example, Args: l.args,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := checkLimit(limit); err != nil {
				return err
			}
			c, err := a.client(cmd.Context())
			if err != nil {
				return err
			}
			path, query, err := l.endpoint(cmd, c, args)
			if err != nil {
				return err
			}
			if !l.public {
				if err := c.RequireAuth(); err != nil {
					return err
				}
			}
			items, err := c.List(cmd.Context(), path, query, limit)
			if err != nil {
				return err
			}
			if jf.enabled(a) {
				return jf.printList(a, items)
			}
			return l.print(items)
		},
	}
	if cmd.Args == nil {
		cmd.Args = cobra.NoArgs
	}
	jf.register(cmd)
	limitFlag(cmd, &limit)
	if l.flags != nil {
		l.flags(cmd)
	}
	return cmd
}

// flagQuery copies the flags the user gave to query. params maps flag names
// to API parameters.
func flagQuery(cmd *cobra.Command, params map[string]string, query url.Values) {
	for flag, param := range params {
		f := cmd.Flags().Lookup(flag)
		if f == nil || !f.Changed {
			continue
		}
		if values, err := cmd.Flags().GetStringSlice(flag); err == nil {
			query[param] = values
		} else {
			query.Set(param, f.Value.String())
		}
	}
}

// column maps a table header to a path of object keys.
type column struct {
	header string
	path   []string
}

func col(header string, path ...string) column { return column{header, path} }

// printColumns prints a table. Columns ending in "At" hold dates.
func (a *app) printColumns(items []api.Object, columns ...column) error {
	var t output.Table
	for _, c := range columns {
		t.Header = append(t.Header, c.header)
	}
	for _, item := range items {
		var row []string
		for _, c := range columns {
			value := str(item, c.path...)
			if last := c.path[len(c.path)-1]; len(last) > 2 && last[len(last)-2:] == "At" {
				value = date(value)
			}
			row = append(row, value)
		}
		t.Add(row...)
	}
	return a.printTable(&t)
}

// eachCmd builds a command that applies one request to every argument. All
// arguments are resolved before anything is changed.
func (a *app) eachCmd(use, short, done string,
	resolve func(context.Context, *api.Client, string) (string, error),
	apply func(context.Context, *api.Client, string) error,
) *cobra.Command {
	return &cobra.Command{
		Use:   use,
		Short: short,
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			c, err := a.client(ctx)
			if err != nil {
				return err
			}
			if err := c.RequireAuth(); err != nil {
				return err
			}
			uids := make([]string, len(args))
			for i, arg := range args {
				if uids[i], err = resolve(ctx, c, arg); err != nil {
					return err
				}
			}
			for i, uid := range uids {
				if err := apply(ctx, c, uid); err != nil {
					return err
				}
				a.log.Infof("%s %s", done, args[i])
			}
			return nil
		},
	}
}
