package cli

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/haturatu/sketchfab-cli/internal/api"
	"github.com/haturatu/sketchfab-cli/internal/output"
)

// jsonFlags are the output options shared by commands that print data.
type jsonFlags struct {
	fields []string
	jq     string
}

func (f *jsonFlags) register(cmd *cobra.Command) {
	cmd.Flags().StringSliceVar(&f.fields, "json", nil, "print JSON with the given `fields` (\"*\" for all)")
	cmd.Flags().StringVar(&f.jq, "jq", "", "filter the JSON output with a jq `expression`")
}

func (f *jsonFlags) enabled(a *app) bool {
	return len(f.fields) > 0 || f.jq != "" || a.cfg.Output == "json"
}

func (f *jsonFlags) selected() []string {
	if len(f.fields) == 1 && f.fields[0] == "*" {
		return nil
	}
	return f.fields
}

func (f *jsonFlags) printList(a *app, items []api.Object) error {
	items, err := output.Select(items, f.selected())
	if err != nil {
		return err
	}
	return output.JSON(a.out, items, f.jq, a.outTTY)
}

func (f *jsonFlags) printOne(a *app, item api.Object) error {
	items, err := output.Select([]api.Object{item}, f.selected())
	if err != nil {
		return err
	}
	return output.JSON(a.out, items[0], f.jq, a.outTTY)
}

func (a *app) printTable(t *output.Table) error {
	return t.Write(a.out, a.outTTY, a.color)
}

// str returns the text at a path of nested object keys, or "".
func str(obj api.Object, path ...string) string {
	var v any = obj
	for _, key := range path {
		m, ok := v.(api.Object)
		if !ok {
			return ""
		}
		v = m[key]
	}
	switch v := v.(type) {
	case nil:
		return ""
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	default:
		return fmt.Sprint(v)
	}
}

// date shortens an API timestamp to its day.
func date(s string) string {
	if len(s) >= len(time.DateOnly) {
		return s[:len(time.DateOnly)]
	}
	return s
}

// names joins the given key of each object in a list.
func names(obj api.Object, list, key string) string {
	items, _ := obj[list].([]any)
	var out []string
	for _, item := range items {
		if m, ok := item.(api.Object); ok {
			out = append(out, str(m, key))
		}
	}
	return strings.Join(out, ", ")
}

// modelStatus summarises processing and publication in one word. Organization
// models have a visibility instead of a published state.
func (a *app) modelStatus(m api.Object) string {
	if state, _ := api.ProcessingState(m); state != "" && state != api.Succeeded {
		return state
	}
	if a.org != "" {
		return strings.ToUpper(str(m, "visibility"))
	}
	if published, ok := m["isPublished"].(bool); ok && !published {
		return "DRAFT"
	}
	if str(m, "publishedAt") == "" {
		return "DRAFT"
	}
	return "PUBLISHED"
}

// licenseName handles the shapes used by different endpoints: an object, a
// plain string, or null.
func licenseName(m api.Object) string {
	if s, ok := m["license"].(string); ok {
		return s
	}
	for _, key := range []string{"slug", "label", "fullName"} {
		if s := str(m, "license", key); s != "" {
			return s
		}
	}
	return ""
}

// field is one line of a detail view.
type field struct{ label, value string }

func (a *app) printFields(fields []field) error {
	width := 0
	for _, f := range fields {
		if f.value != "" {
			width = max(width, len(f.label))
		}
	}
	for _, f := range fields {
		if f.value == "" {
			continue
		}
		var err error
		if a.outTTY {
			_, err = fmt.Fprintf(a.out, "%-*s  %s\n", width+1, f.label+":", output.Clean(f.value))
		} else {
			_, err = fmt.Fprintf(a.out, "%s\t%s\n", strings.ToLower(f.label), output.Clean(f.value))
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	value, exp := float64(n)/unit, 0
	for value >= unit && exp < 4 {
		value /= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", value, "KMGTP"[exp])
}

// objects converts a decoded JSON array, skipping anything but objects.
func objects(v any) []api.Object {
	items, _ := v.([]any)
	out := []api.Object{}
	for _, item := range items {
		if obj, ok := item.(api.Object); ok {
			out = append(out, obj)
		}
	}
	return out
}
