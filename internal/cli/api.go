package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/haturatu/sketchfab-cli/internal/api"
	"github.com/haturatu/sketchfab-cli/internal/output"
)

type apiOptions struct {
	method   string
	fields   []string
	headers  []string
	input    string
	jq       string
	paginate bool
	include  bool
}

func newAPICmd(a *app) *cobra.Command {
	var o apiOptions
	cmd := &cobra.Command{
		Use:   "api PATH",
		Short: "Call the Sketchfab API directly",
		Long: `Call the Sketchfab Data API v3 and print the response.

PATH is relative to https://api.sketchfab.com/v3. The method defaults to GET, or
POST when fields or a body are given. Fields are sent as a query string for GET
and DELETE, and as multipart/form-data otherwise. Repeat a field to send a list;
a value of the form @file uploads that file.

The response to /me contains your API token.

API reference: https://docs.sketchfab.com/data-api/v3/`,
		Example: `  sf api /licenses --jq '.results[].slug'
  sf api /me/models --paginate
  sf api /models/MODEL_UID --method PATCH -f name="New name"
  sf api /models/MODEL_UID/options -X PATCH -f shading=shadeless`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.callAPI(cmd, args[0], &o)
		},
	}
	fl := cmd.Flags()
	fl.StringVarP(&o.method, "method", "X", "", "HTTP method")
	fl.StringArrayVarP(&o.fields, "field", "f", nil, "add a `key=value` parameter")
	fl.StringArrayVarP(&o.headers, "header", "H", nil, "add a `key:value` request header")
	fl.StringVar(&o.input, "input", "", "send `file` as a JSON body (\"-\" for stdin)")
	fl.StringVar(&o.jq, "jq", "", "filter the response with a jq `expression`")
	fl.BoolVar(&o.paginate, "paginate", false, "fetch every page and print one array of results")
	fl.BoolVarP(&o.include, "include", "i", false, "print the response status and headers")
	cmd.MarkFlagsMutuallyExclusive("field", "input")
	cmd.MarkFlagsMutuallyExclusive("paginate", "input")
	cmd.MarkFlagsMutuallyExclusive("paginate", "include")
	return cmd
}

func (a *app) callAPI(cmd *cobra.Command, path string, o *apiOptions) error {
	ctx := cmd.Context()
	method := strings.ToUpper(o.method)
	if method == "" {
		method = http.MethodGet
		if (len(o.fields) > 0 && !o.paginate) || o.input != "" {
			method = http.MethodPost
		}
	}
	header := http.Header{}
	for _, h := range o.headers {
		k, v, ok := strings.Cut(h, ":")
		if !ok {
			return fmt.Errorf("invalid header %q; use key:value", h)
		}
		header.Add(strings.TrimSpace(k), strings.TrimSpace(v))
	}
	query := url.Values{}
	var form api.Form
	fileField, filePath := "", ""
	for _, f := range o.fields {
		k, v, ok := strings.Cut(f, "=")
		if !ok || k == "" {
			return fmt.Errorf("invalid field %q; use key=value", f)
		}
		inQuery := method == http.MethodGet || method == http.MethodDelete
		switch {
		case inQuery:
			query.Add(k, v)
		case strings.HasPrefix(v, "@"):
			if fileField != "" {
				return errors.New("only one file can be uploaded per request")
			}
			fileField, filePath = k, v[1:]
		default:
			form.Add(k, v)
		}
	}
	c, err := a.client(cmd.Context())
	if err != nil {
		return err
	}

	if o.paginate {
		if method != http.MethodGet {
			return errors.New("--paginate only works with GET")
		}
		if len(header) > 0 {
			return errors.New("--paginate does not support --header")
		}
		items, err := c.List(ctx, path, query, 0)
		if err != nil {
			return err
		}
		return output.JSON(a.out, items, o.jq, a.outTTY)
	}

	var res *api.Response
	switch {
	case fileField != "":
		if len(header) > 0 {
			return errors.New("--header cannot be combined with a file upload")
		}
		res, err = a.sendAPIFile(cmd, c, method, path, form, fileField, filePath)
	case o.input != "":
		var text string
		if text, err = a.readTextFile(o.input); err != nil {
			return err
		}
		if header.Get("Content-Type") == "" {
			header.Set("Content-Type", "application/json")
		}
		res, err = c.Request(ctx, method, path, query, []byte(text), header)
	case len(form) > 0:
		body, contentType, encErr := form.Encode()
		if encErr != nil {
			return encErr
		}
		header.Set("Content-Type", contentType)
		res, err = c.Request(ctx, method, path, query, body, header)
	default:
		res, err = c.Request(ctx, method, path, query, nil, header)
	}
	if res == nil {
		return err
	}
	// Print error bodies too: they explain what was wrong with the request.
	return errors.Join(err, a.printResponse(res, o, err != nil))
}

func (a *app) sendAPIFile(cmd *cobra.Command, c *api.Client, method, path string, form api.Form, name, file string) (*api.Response, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", file)
	}
	reader, done := a.track(f, "Uploading "+filepath.Base(file), info.Size())
	defer done()
	return c.SendFile(cmd.Context(), method, path, form, name, filepath.Base(file), reader, info.Size())
}

func (a *app) printResponse(res *api.Response, o *apiOptions, failed bool) error {
	if o.include {
		fmt.Fprintf(a.out, "%s %d %s\n", res.Proto, res.StatusCode, http.StatusText(res.StatusCode))
		for _, k := range slices.Sorted(maps.Keys(res.Header)) {
			fmt.Fprintf(a.out, "%s: %s\n", k, strings.Join(res.Header[k], ", "))
		}
		fmt.Fprintln(a.out)
	}
	if len(res.Body) == 0 {
		return nil
	}
	var v any
	if json.Unmarshal(res.Body, &v) != nil {
		if failed {
			// Sketchfab answers unknown paths with a full HTML page.
			return nil
		}
		_, err := a.out.Write(res.Body)
		return err
	}
	if o.jq != "" && !failed {
		return output.JSON(a.out, v, o.jq, a.outTTY)
	}
	if a.outTTY {
		return output.JSON(a.out, v, "", true)
	}
	_, err := io.WriteString(a.out, strings.TrimRight(string(res.Body), "\n")+"\n")
	return err
}
