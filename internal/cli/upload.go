package cli

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/haturatu/sketchfab-cli/internal/api"
)

const pollInterval = 2 * time.Second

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
	m, err := c.WaitProcessed(ctx, uid, pollInterval, func(state string) {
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

An interrupted upload is never retried, because that could create a duplicate.`,
		Example: `  sf model upload model.glb
  sf model upload model.blend --name "Kasane Teto" --publish
  sf model upload ./gltf-export --wait --json uid,viewerUrl`,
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
			path := filepath.Clean(args[0])
			file, err := openUpload(ctx, path)
			if err != nil {
				return err
			}
			defer file.close()
			if fields.name == "" {
				form.Add("name", strings.TrimSuffix(file.name, filepath.Ext(file.name)))
			}
			isDraft := a.cfg.Upload.Draft
			if draft || publish {
				isDraft = draft
			}
			form.Add("isPublished", strconv.FormatBool(!isDraft))

			uid, err := a.upload(ctx, c, form, file, timeout)
			if err != nil {
				return err
			}
			model := api.Object{"uid": uid, "viewerUrl": modelURL(uid), "uri": c.BaseURL + "/models/" + uid}
			if wait.enabled {
				if model, err = wait.run(ctx, a, c, uid); err != nil {
					return err
				}
			}
			if jf.enabled(a) {
				return jf.printOne(a, model)
			}
			_, err = fmt.Fprintln(a.out, str(model, "viewerUrl"))
			return err
		},
	}
	jf.register(cmd)
	fields.register(cmd)
	wait.register(cmd)
	cmd.Flags().BoolVar(&draft, "draft", false, "keep the model unpublished")
	cmd.Flags().BoolVar(&publish, "publish", false, "publish the model once processed")
	cmd.Flags().DurationVar(&timeout, "timeout", 2*time.Hour, "abort the transfer after this long")
	cmd.MarkFlagsMutuallyExclusive("draft", "publish")
	return cmd
}

func (a *app) upload(ctx context.Context, c *api.Client, form api.Form, file *uploadFile, timeout time.Duration) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	reader, done := a.track(file, "Uploading "+file.name, file.size)
	uid, err := c.Upload(ctx, form, file.name, reader, file.size)
	done()
	var apiErr *api.Error
	if err != nil && !errors.As(err, &apiErr) {
		return "", fmt.Errorf("upload interrupted; the model may still exist, so check 'sf model list' before trying again: %w", err)
	}
	return uid, err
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
