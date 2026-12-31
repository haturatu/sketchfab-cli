package cli

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/haturatu/sketchfab-cli/internal/api"
	"github.com/haturatu/sketchfab-cli/internal/output"
)

// waitFlags control waiting for server-side processing.
type waitFlags struct {
	enabled bool
	timeout time.Duration
}

func (w *waitFlags) register(cmd *cobra.Command) {
	cmd.Flags().BoolVar(&w.enabled, "wait", false, "wait until Sketchfab has processed the model")
	cmd.Flags().DurationVar(&w.timeout, "wait-timeout", 30*time.Minute, "give up waiting after this long")
}

func (w *waitFlags) run(ctx context.Context, a *app, c *api.Client, uid string) (api.Object, error) {
	ctx, cancel := context.WithTimeout(ctx, w.timeout)
	defer cancel()
	m, err := c.WaitProcessed(ctx, uid, a.pollInterval, func(state string) {
		fmt.Fprintf(a.err, "%s: %s\n", uid, state)
	})
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return nil, fmt.Errorf("model %s was not processed within %s; check it with 'sf model status %s'", uid, w.timeout, uid)
	}
	return m, err
}

func newModelUploadCmd(a *app) *cobra.Command {
	var jf jsonFlags
	var fields modelFields
	var options viewOptions
	var wait waitFlags
	var draft, publish bool
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "upload PATH",
		Short: "Upload a model",
		Long: `Upload a model file, a zip archive or a directory, and print its URL.

A directory is zipped first; use one for .gltf or .obj files that reference
separate buffers, materials or textures. Models stay unpublished drafts unless
you pass --publish or set upload.draft to false.

With --org, --project is required. Organization models have no draft state: they
are visible to the organization only unless you pass --visibility.

An interrupted upload is never retried, because that could create a duplicate.`,
		Example: `  sf model upload model.glb
  sf model upload model.blend --name "Kasane Teto" --publish
  sf model upload ./gltf-export --wait --json uid,viewerUrl
  sf model upload model.glb --org my-team --project PROJECT_UID`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			c, err := a.client(cmd.Context())
			if err != nil {
				return err
			}
			if err := c.RequireAuth(); err != nil {
				return err
			}
			form, err := fields.form(a, cmd)
			if err != nil {
				return err
			}
			if a.org != "" && fields.project == "" {
				return errNoProject
			}
			view, err := options.json(cmd)
			if err != nil {
				return err
			}
			if view != "" {
				form.Add("options", view)
			}
			if err := checkLicense(ctx, c, fields.license); err != nil {
				return err
			}
			path := filepath.Clean(args[0])
			file, err := openUpload(ctx, path)
			if err != nil {
				return err
			}
			defer file.close()
			if fields.name == "" {
				form.Add("name", strings.TrimSuffix(file.name, filepath.Ext(file.name)))
			}
			if a.org == "" {
				isDraft := a.cfg.Upload.Draft
				if draft || publish {
					isDraft = draft
				}
				form.Add("isPublished", strconv.FormatBool(!isDraft))
			}

			var created api.Object
			err = a.transfer(ctx, file, timeout, func(ctx context.Context, r io.Reader) error {
				created, err = c.Upload(ctx, form, file.name, r, file.size)
				return err
			})
			if err != nil {
				return uploadError(err, "the model may still exist, so check 'sf model list' before trying again")
			}
			uid := str(created, "uid")
			model := api.Object{"uid": uid, "viewerUrl": viewerURL(created, uid), "uri": c.BaseURL + c.ModelsPath + "/" + uid}
			if wait.enabled {
				if model, err = wait.run(ctx, a, c, uid); err != nil {
					return err
				}
			}
			if jf.enabled(a) {
				return jf.printOne(a, model)
			}
			_, err = fmt.Fprintln(a.out, viewerURL(model, uid))
			return err
		},
	}
	jf.register(cmd)
	fields.register(cmd)
	options.register(cmd)
	a.orgFlag(cmd, "upload to this organization")
	licenseFlag(cmd, &fields.license, licenseUsage)
	wait.register(cmd)
	cmd.Flags().BoolVar(&draft, "draft", false, "keep the model unpublished")
	cmd.Flags().BoolVar(&publish, "publish", false, "publish the model once processed")
	cmd.Flags().DurationVar(&timeout, "timeout", 2*time.Hour, "abort the transfer after this long")
	cmd.MarkFlagsMutuallyExclusive("draft", "publish")
	return cmd
}

var errNoProject = errors.New("an organization model needs --project; see 'sf org project list'")

func newModelReplaceCmd(a *app) *cobra.Command {
	var fields modelFields
	var wait waitFlags
	var yes bool
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "replace MODEL PATH",
		Short: "Replace the file of a model",
		Long: `Upload a new file for an existing model, keeping its UID and URL.

The previous file cannot be restored. The model stays published or a draft, as
it was. PATH works as in 'sf model upload'.

The API does not report whether the inspector and AR are enabled, so pass
--inspectable and --ar again if you use them. Downloadable models always keep
the inspector.

With --org, --project is required, because the API does not report the project
of a model either. The visibility is kept.`,
		Example: `  sf model replace MODEL_UID model.glb --wait`,
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			c, uid, err := a.ownModel(cmd, args[0])
			if err != nil {
				return err
			}
			form, err := fields.form(a, cmd)
			if err != nil {
				return err
			}
			if a.org != "" && fields.project == "" {
				return errNoProject
			}
			file, err := openUpload(ctx, filepath.Clean(args[1]))
			if err != nil {
				return err
			}
			defer file.close()
			model, err := c.Model(ctx, uid, "")
			if err != nil {
				return err
			}
			// The API documents defaults for fields left out of a replacement:
			// a draft would be published and the flags would be reset.
			if a.org == "" {
				form.Add("isPublished", strconv.FormatBool(str(model, "publishedAt") != ""))
			} else if fields.visibility == "" {
				current := str(model, "visibility")
				switch current {
				case "":
					return errors.New("the API did not report the visibility of the model; pass --visibility")
				case "protected":
					return errors.New("the model is protected by a password; pass --password-file to keep it protected or --visibility to change that")
				}
				form.Add("visibility", current)
			}
			if model["isAgeRestricted"] == true && !cmd.Flags().Changed("age-restricted") {
				form.Add("isAgeRestricted", "true")
			}
			if model["isDownloadable"] == true && !cmd.Flags().Changed("inspectable") {
				form.Add("isInspectable", "true")
			}
			question := fmt.Sprintf("Replace the file of %q (%s) with %s?", output.Clean(str(model, "name")), uid, file.name)
			if err := a.confirm(ctx, yes, question); err != nil {
				return err
			}
			err = a.transfer(ctx, file, timeout, func(ctx context.Context, r io.Reader) error {
				_, err := c.SendFile(ctx, http.MethodPut, c.ModelsPath+"/"+uid, form, "modelFile", file.name, r, file.size)
				return err
			})
			if err != nil {
				return uploadError(err, "the file may have been replaced anyway, so check the model before trying again")
			}
			if wait.enabled {
				// Do not mistake the state of the previous file for the new one.
				if err := api.Sleep(ctx, a.pollInterval); err != nil {
					return err
				}
				if _, err := wait.run(ctx, a, c, uid); err != nil {
					return err
				}
			}
			_, err = fmt.Fprintln(a.out, viewerURL(model, uid))
			return err
		},
	}
	fields.register(cmd)
	a.orgFlag(cmd, orgModelUsage)
	wait.register(cmd)
	yesFlag(cmd, &yes)
	cmd.Flags().DurationVar(&timeout, "timeout", 2*time.Hour, "abort the transfer after this long")
	return cmd
}

// transfer runs send with a progress display and its own time limit.
func (a *app) transfer(ctx context.Context, file *uploadFile, timeout time.Duration, send func(context.Context, io.Reader) error) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	reader, done := a.track(file, "Uploading "+file.name, file.size)
	defer done()
	return send(ctx, reader)
}

// uploadError adds advice when it is unknown whether the server got the file.
func uploadError(err error, advice string) error {
	var apiErr *api.Error
	if errors.As(err, &apiErr) {
		return err
	}
	return fmt.Errorf("upload interrupted; %s: %w", advice, err)
}

// uploadFile is an open file ready to be sent.
type uploadFile struct {
	*os.File
	name  string
	size  int64
	close func()
}

func openUpload(ctx context.Context, path string) (*uploadFile, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return zipDir(ctx, path)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	if info.Size() == 0 {
		return nil, fmt.Errorf("%s is empty", path)
	}
	switch ext := strings.ToLower(filepath.Ext(path)); ext {
	case ".pmx", ".pmd", ".vmd":
		return nil, fmt.Errorf("Sketchfab does not accept %s files; convert the model to GLB first", ext)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	return &uploadFile{File: f, name: filepath.Base(path), size: info.Size(), close: func() { f.Close() }}, nil
}

// zipDir packs the regular files of a directory into a temporary archive.
// Hidden files and symbolic links are left out.
func zipDir(ctx context.Context, dir string) (*uploadFile, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp("", "sf-upload-*.zip")
	if err != nil {
		return nil, err
	}
	cleanup := func() {
		tmp.Close()
		os.Remove(tmp.Name())
	}
	count := 0
	w := zip.NewWriter(tmp)
	err = filepath.WalkDir(abs, func(path string, d fs.DirEntry, err error) error {
		if err == nil {
			err = ctx.Err()
		}
		if err != nil || path == abs {
			return err
		}
		if strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(abs, path)
		if err != nil {
			return err
		}
		dst, err := w.Create(filepath.ToSlash(rel))
		if err != nil {
			return err
		}
		src, err := os.Open(path)
		if err != nil {
			return err
		}
		defer src.Close()
		count++
		_, err = io.Copy(dst, src)
		return err
	})
	if err = errors.Join(err, w.Close()); err == nil && count == 0 {
		err = fmt.Errorf("%s contains no files", dir)
	}
	var size int64
	if err == nil {
		size, err = tmp.Seek(0, io.SeekEnd)
	}
	if err == nil {
		_, err = tmp.Seek(0, io.SeekStart)
	}
	if err != nil {
		cleanup()
		return nil, err
	}
	return &uploadFile{File: tmp, name: filepath.Base(abs) + ".zip", size: size, close: cleanup}, nil
}
