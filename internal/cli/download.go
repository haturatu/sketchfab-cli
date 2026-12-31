package cli

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode"

	"github.com/spf13/cobra"

	"github.com/haturatu/sketchfab-cli/internal/api"
	"github.com/haturatu/sketchfab-cli/internal/config"
	"github.com/haturatu/sketchfab-cli/internal/output"
)

type downloader struct {
	a        *app
	c        *api.Client
	format   string
	output   string
	password string
	extract  bool
	force    bool
	metadata bool
	cache    bool
	// many is set when several models share the output directory.
	many bool
}

func newModelDownloadCmd(a *app) *cobra.Command {
	var jf jsonFlags
	var d downloader
	var passwordFile string
	var noExtract, noMetadata, blender bool
	var jobs int
	cmd := &cobra.Command{
		Use:   "download MODEL...",
		Short: "Download models",
		Long: `Download models through the official download API and print the saved paths.

Only models whose author allows downloads are available, and an account is
required. glTF archives are extracted into a directory. The author, license and
attribution text are saved next to each model in a .metadata.json file: most
licenses require you to credit the author.

--output names a directory if it exists, ends with a slash, or several models
are given; otherwise it names the file. "-" writes a single archive to stdout.`,
		Example: `  sf model download MODEL_UID
  sf model download MODEL_UID --format gltf --output ./assets/
  sf search models chair --downloadable --license cc0 --jq '.[].uid' |
    xargs sf model download --jobs 4 --output ./assets/`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			uids, err := modelUIDs(args)
			if err != nil {
				return err
			}
			if d.format == "" {
				d.format = a.cfg.DownloadFormat
			}
			if !cmd.Flags().Changed("cache") {
				d.cache = a.cfg.Cache
			}
			d.a, d.many = a, len(uids) > 1
			d.extract, d.metadata = !noExtract, !noMetadata
			switch {
			case jobs < 1:
				return errors.New("--jobs must be at least 1")
			case d.output == "-" && (d.many || blender || jf.enabled(a)):
				return errors.New("--output - works with a single model and without --json, --jq or --blender")
			case blender && d.format == "source":
				return errors.New("--blender cannot import the source format")
			case blender && d.format == "gltf" && noExtract:
				return errors.New("--blender needs the glTF archive to be extracted")
			}
			if d.password, err = a.readPassword(passwordFile); err != nil {
				return err
			}
			if d.c, err = a.client(cmd.Context()); err != nil {
				return err
			}
			if err := d.c.RequireAuth(); err != nil {
				return err
			}
			if d.output == "-" {
				return d.stream(ctx, uids[0])
			}
			results, err := d.all(ctx, uids, jobs)
			// Report what was saved even if other downloads failed.
			if jf.enabled(a) {
				err = errors.Join(err, jf.printList(a, results))
			} else {
				for _, r := range results {
					fmt.Fprintln(a.out, str(r, "path"))
				}
			}
			if err != nil || !blender {
				return err
			}
			return openInBlender(results)
		},
	}
	jf.register(cmd)
	fl := cmd.Flags()
	enumFlag(cmd, &d.format, "format", "archive format: glb, gltf, usdz or source (default from config: glb)", config.Formats...)
	fl.StringVarP(&d.output, "output", "o", "", "output file or directory (\"-\" for stdout)")
	fl.BoolVarP(&d.force, "force", "f", false, "replace existing files")
	fl.BoolVar(&noExtract, "no-extract", false, "keep the glTF zip archive as it is")
	fl.BoolVar(&noMetadata, "no-metadata", false, "do not write the .metadata.json file")
	fl.BoolVar(&d.cache, "cache", false, "reuse and keep archives in the cache directory")
	fl.BoolVar(&blender, "blender", false, "import the result into a new Blender session")
	fl.IntVarP(&jobs, "jobs", "j", 3, "number of parallel downloads")
	passwordFlag(cmd, &passwordFile, "read the password of a protected model from `file` (\"-\" for stdin)")
	a.orgFlag(cmd, "the models belong to this organization")
	return cmd
}

// all downloads every model and returns the successful results in order.
func (d *downloader) all(ctx context.Context, uids []string, jobs int) ([]api.Object, error) {
	results := make([]api.Object, len(uids))
	errs := make([]error, len(uids))
	slots := make(chan struct{}, jobs)
	var wg sync.WaitGroup
	for i, uid := range uids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			if errs[i] = ctx.Err(); errs[i] != nil {
				return
			}
			if results[i], errs[i] = d.one(ctx, uid); errs[i] != nil {
				errs[i] = fmt.Errorf("%s: %w", uid, errs[i])
			}
		}()
	}
	wg.Wait()
	saved := slices.DeleteFunc(results, func(r api.Object) bool { return r == nil })
	return saved, errors.Join(errs...)
}

func (d *downloader) one(ctx context.Context, uid string) (api.Object, error) {
	model, err := d.c.Model(ctx, uid, d.password)
	if err != nil {
		return nil, err
	}
	extracting := d.format == "gltf" && d.extract
	ext := "." + d.format
	switch {
	case extracting:
		ext = ""
	case d.format == "gltf":
		ext = ".zip"
	}
	var archive api.Archive
	if d.format == "source" {
		// The extension of the original upload is only known from its URL.
		if archive, err = d.archive(ctx, uid); err != nil {
			return nil, err
		}
		ext = urlExt(archive.URL)
	}
	target := d.target(model, uid, ext)
	if _, err := os.Lstat(target); err == nil && !d.force {
		return nil, fmt.Errorf("%s already exists; pass --force to replace it", target)
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return nil, err
	}

	source := ""
	// Without updatedAt, which organization models lack, a cached archive could
	// be outdated.
	if d.cache && str(model, "updatedAt") != "" {
		dir, err := downloadCacheDir()
		if err != nil {
			return nil, err
		}
		// updatedAt changes when the author replaces the model.
		key := sha256.Sum256([]byte(str(model, "updatedAt")))
		source = filepath.Join(dir, fmt.Sprintf("%s-%x.%s", uid, key[:6], d.format))
	}
	zipPath := target
	if extracting {
		zipPath = target + ".zip.partial"
		defer os.Remove(zipPath)
	}
	fetch := func(dst string) error {
		if archive.URL == "" {
			if archive, err = d.archive(ctx, uid); err != nil {
				return err
			}
		}
		return d.fetch(ctx, archive, str(model, "name"), dst)
	}
	if source == "" {
		err = fetch(zipPath)
	} else {
		if _, statErr := os.Stat(source); statErr != nil {
			if err := os.MkdirAll(filepath.Dir(source), 0o700); err != nil {
				return nil, err
			}
			err = fetch(source)
		}
		if err == nil {
			err = copyFile(ctx, source, zipPath)
		}
	}
	if err != nil {
		return nil, err
	}
	if extracting {
		if err := replaceWithArchive(ctx, zipPath, target); err != nil {
			return nil, err
		}
	}

	meta := metadata(model, uid)
	meta["format"] = d.format
	if d.metadata {
		if err := writeMetadata(strings.TrimSuffix(target, ext)+".metadata.json", meta); err != nil {
			return nil, err
		}
	}
	meta["path"] = target
	return meta, nil
}

func (d *downloader) archive(ctx context.Context, uid string) (api.Archive, error) {
	archives, err := d.c.Downloads(ctx, uid, d.password)
	if err != nil {
		return api.Archive{}, err
	}
	archive, ok := archives[d.format]
	if !ok {
		available := strings.Join(slices.Sorted(maps.Keys(archives)), ", ")
		return archive, fmt.Errorf("format %s is not available (available: %s)", d.format, available)
	}
	return archive, nil
}

func (d *downloader) stream(ctx context.Context, uid string) error {
	archive, err := d.archive(ctx, uid)
	if err != nil {
		return err
	}
	body, _, err := d.c.Open(ctx, archive.URL)
	if err != nil {
		return err
	}
	defer body.Close()
	_, err = io.Copy(d.a.out, body)
	return err
}

// fetch saves an archive under a temporary name and renames it when complete.
func (d *downloader) fetch(ctx context.Context, archive api.Archive, label, dst string) error {
	body, size, err := d.c.Open(ctx, archive.URL)
	if err != nil {
		return err
	}
	defer body.Close()
	if size <= 0 {
		size = archive.Size
	}
	var reader io.Reader = body
	done := func() {}
	// Parallel transfers would overwrite each other's progress line.
	if !d.many {
		reader, done = d.a.track(body, "Downloading", size)
	}
	err = writeFile(dst, reader)
	done()
	if err == nil && d.many && d.a.errTTY {
		fmt.Fprintf(d.a.err, "Downloaded %q\n", label)
	}
	return err
}

// target decides where a model is saved. ext is empty for a directory.
func (d *downloader) target(model api.Object, uid, ext string) string {
	name := slug(str(model, "name")) + "-" + uid[:8] + ext
	if d.output == "" {
		return name
	}
	info, err := os.Stat(d.output)
	isDir := err == nil && info.IsDir()
	if d.many || isDir || os.IsPathSeparator(d.output[len(d.output)-1]) {
		return filepath.Join(d.output, name)
	}
	return filepath.Clean(d.output)
}

// slug reduces a model name to a portable file name.
func slug(name string) string {
	var b strings.Builder
	dash, n := false, 0
	for _, r := range strings.ToLower(name) {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsMark(r) {
			dash = b.Len() > 0
			continue
		}
		if dash {
			b.WriteByte('-')
			dash = false
		}
		b.WriteRune(r)
		if n++; n == 60 {
			break
		}
	}
	if b.Len() == 0 {
		return "model"
	}
	return b.String()
}

func urlExt(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ".zip"
	}
	ext := strings.ToLower(path.Ext(u.Path))
	if len(ext) < 2 || len(ext) > 8 || strings.ContainsFunc(ext[1:], func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}) {
		return ".zip"
	}
	return ext
}

func writeFile(dst string, r io.Reader) error {
	partial := dst + ".partial"
	f, err := os.Create(partial)
	if err != nil {
		return err
	}
	defer os.Remove(partial)
	_, err = io.Copy(f, r)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(partial, dst)
}

func copyFile(ctx context.Context, src, dst string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	return writeFile(dst, f)
}

// replaceWithArchive extracts a zip beside target, then swaps it in, so that a
// broken archive never leaves a half-written directory.
func replaceWithArchive(ctx context.Context, archive, target string) error {
	tmp, err := os.MkdirTemp(filepath.Dir(target), ".sf-extract-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	content := filepath.Join(tmp, "content")
	if err := os.Mkdir(content, 0o755); err != nil {
		return err
	}
	if err := extractZip(ctx, archive, content); err != nil {
		return err
	}
	// Only reached for an existing target with --force.
	if err := os.RemoveAll(target); err != nil {
		return err
	}
	return os.Rename(content, target)
}

func extractZip(ctx context.Context, archive, dir string) error {
	r, err := zip.OpenReader(archive)
	if err != nil {
		return fmt.Errorf("open archive: %w", err)
	}
	defer r.Close()
	for _, f := range r.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := filepath.FromSlash(f.Name)
		if !filepath.IsLocal(name) {
			return fmt.Errorf("unsafe path %q in archive", f.Name)
		}
		dst := filepath.Join(dir, name)
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(dst, 0o755); err != nil {
				return err
			}
			continue
		}
		if !f.Mode().IsRegular() {
			return fmt.Errorf("unsupported entry %q in archive", f.Name)
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		src, err := f.Open()
		if err != nil {
			return err
		}
		err = writeFile(dst, src)
		src.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// metadata collects what is needed to credit the author.
func metadata(model api.Object, uid string) api.Object {
	link := str(model, "viewerUrl")
	if link == "" {
		link = modelURL(uid)
	}
	author := str(model, "user", "displayName")
	if author == "" {
		author = str(model, "user", "username")
	}
	meta := api.Object{
		"uid":       uid,
		"name":      str(model, "name"),
		"url":       link,
		"author":    author,
		"authorUrl": str(model, "user", "profileUrl"),
		"license":   nil,
		"updatedAt": model["updatedAt"],
	}
	attribution := fmt.Sprintf("%q (%s) by %s (%s)", str(model, "name"), link, author, str(model, "user", "profileUrl"))
	if l, ok := model["license"].(api.Object); ok {
		meta["license"] = api.Object{
			"slug": l["slug"], "name": l["fullName"], "url": l["url"], "requirements": l["requirements"],
		}
		attribution += " is licensed under " + str(l, "fullName")
		if u := str(l, "url"); u != "" {
			attribution += " (" + u + ")"
		}
	}
	meta["attribution"] = attribution
	return meta
}

func openInBlender(results []api.Object) error {
	const script = `import bpy, sys
for p in sys.argv[sys.argv.index("--") + 1:]:
    if p.endswith(".usdz"):
        bpy.ops.wm.usd_import(filepath=p)
    else:
        bpy.ops.import_scene.gltf(filepath=p)
`
	args := []string{"--python-expr", script, "--"}
	for _, r := range results {
		p, err := filepath.Abs(str(r, "path"))
		if err != nil {
			return err
		}
		if info, err := os.Stat(p); err == nil && info.IsDir() {
			p = filepath.Join(p, "scene.gltf")
		}
		args = append(args, p)
	}
	if err := exec.Command("blender", args...).Start(); err != nil {
		return fmt.Errorf("start Blender: %w", err)
	}
	return nil
}
func writeMetadata(path string, meta api.Object) error {
	var buf bytes.Buffer
	if err := output.JSON(&buf, meta, "", true); err != nil {
		return err
	}
	return writeFile(path, &buf)
}
