// Package output renders command results as tables or JSON.
package output

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/itchyny/gojq"
)

// Select keeps only the named top-level fields of each item. Naming a field no
// item has is an error, since it is almost always a typo.
func Select(items []map[string]any, fields []string) ([]map[string]any, error) {
	if len(fields) == 0 {
		return items, nil
	}
	known := map[string]bool{}
	for _, item := range items {
		for k := range item {
			known[k] = true
		}
	}
	selected := make([]map[string]any, len(items))
	for _, f := range fields {
		if len(items) > 0 && !known[f] {
			return nil, fmt.Errorf("unknown JSON field %q; available fields: %s", f, strings.Join(slices.Sorted(maps.Keys(known)), ", "))
		}
	}
	for i, item := range items {
		selected[i] = make(map[string]any, len(fields))
		for _, f := range fields {
			selected[i][f] = item[f]
		}
	}
	return selected, nil
}

// JSON writes v, or the results of the jq expression applied to v. Strings
// produced by jq are printed raw, like "jq -r".
func JSON(w io.Writer, v any, jq string, indent bool) error {
	if jq == "" {
		return encode(w, v, indent)
	}
	query, err := gojq.Parse(jq)
	if err != nil {
		return fmt.Errorf("parse jq expression: %w", err)
	}
	code, err := gojq.Compile(query)
	if err != nil {
		return fmt.Errorf("compile jq expression: %w", err)
	}
	// gojq only accepts the types encoding/json produces.
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	var input any
	if err := json.Unmarshal(raw, &input); err != nil {
		return err
	}
	iter := code.Run(input)
	for {
		result, ok := iter.Next()
		if !ok {
			return nil
		}
		if err, ok := result.(error); ok {
			return fmt.Errorf("jq: %w", err)
		}
		if s, ok := result.(string); ok {
			if _, err := fmt.Fprintln(w, s); err != nil {
				return err
			}
			continue
		}
		if err := encode(w, result, indent); err != nil {
			return err
		}
	}
}

func encode(w io.Writer, v any, indent bool) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if indent {
		enc.SetIndent("", "  ")
	}
	if err := enc.Encode(v); err != nil {
		return err
	}
	_, err := w.Write(buf.Bytes())
	return err
}
