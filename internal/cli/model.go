package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/haturatu/sketchfab-cli/internal/api"
	"github.com/haturatu/sketchfab-cli/internal/output"
)

// licenses are the slugs known at release time. The API reference lags behind
// the service, so other values are checked against GET /licenses.
var licenses = []string{"by", "by-sa", "by-nd", "by-nc", "by-nc-sa", "by-nc-nd", "cc0", "free-st", "st", "ed"}

func licenseFlag(cmd *cobra.Command, dst *string, usage string) {
	cmd.Flags().StringVar(dst, "license", "", usage+": "+strings.Join(licenses, ", "))
	_ = cmd.RegisterFlagCompletionFunc("license", cobra.FixedCompletions(licenses, cobra.ShellCompDirectiveNoFileComp))
}

// checkLicense catches typos before a long upload or a search that would
// silently match nothing.
func checkLicense(ctx context.Context, c *api.Client, slug string) error {
	if slug == "" || slices.Contains(licenses, slug) {
		return nil
	}
	items, err := c.List(ctx, "/licenses", nil, 0)
	if err != nil {
		return err
	}
	var available []string
	for _, item := range items {
		if str(item, "slug") == slug {
			return nil
		}
		available = append(available, str(item, "slug"))
	}
	return fmt.Errorf("unknown license %q; available: %s", slug, strings.Join(available, ", "))
}

func newModelCmd(a *app) *cobra.Command {
	return group("model", "Manage 3D models",
		newModelListCmd(a), newModelViewCmd(a), newModelUploadCmd(a), newModelDownloadCmd(a),
		newModelEditCmd(a), newModelReplaceCmd(a), newModelExtraCmd(a), newModelPublishCmd(a, true), newModelPublishCmd(a, false),
		newModelStatusCmd(a), newModelDeleteCmd(a), newModelLikeCmd(a, true), newModelLikeCmd(a, false))
}

func limitFlag(cmd *cobra.Command, limit *int) {
	cmd.Flags().IntVarP(limit, "limit", "L", 30, "maximum number of results (0 for all)")
}

func checkLimit(limit int) error {
	if limit < 0 {
		return errors.New("--limit must not be negative")
	}
	return nil
}

func newModelViewCmd(a *app) *cobra.Command {
	var jf jsonFlags
	var web bool
	var passwordFile string
	cmd := &cobra.Command{
		Use:   "view MODEL",
		Short: "Show a model",
		Long:  "Show a model. MODEL is a UID or a Sketchfab URL.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			uid, err := api.ParseModelUID(args[0])
			if err != nil {
				return err
			}
			if web && a.org == "" {
				return a.openURL(modelURL(uid))
			}
			password, err := a.readPassword(passwordFile)
			if err != nil {
				return err
			}
			c, err := a.client(cmd.Context())
			if err != nil {
				return err
			}
			m, err := c.Model(cmd.Context(), uid, password)
			if err != nil {
				return err
			}
			if web {
				return a.openURL(viewerURL(m, uid))
			}
			if jf.enabled(a) {
				return jf.printOne(a, m)
			}
			if err := a.printFields([]field{
				{"Name", str(m, "name")},
				{"UID", uid},
				{"Author", str(m, "user", "username")},
				{"Status", a.modelStatus(m)},
				{"License", str(m, "license", "label")},
				{"Downloadable", str(m, "isDownloadable")},
				{"Faces", str(m, "faceCount")},
				{"Vertices", str(m, "vertexCount")},
				{"Materials", str(m, "materialCount")},
				{"Textures", str(m, "textureCount")},
				{"Animations", str(m, "animationCount")},
				{"PBR", str(m, "pbrType")},
				{"Views", str(m, "viewCount")},
				{"Likes", str(m, "likeCount")},
				{"Tags", names(m, "tags", "slug")},
				{"Org tags", names(m, "orgTags", "slug")},
				{"Categories", names(m, "categories", "slug")},
				{"Created", date(str(m, "createdAt"))},
				{"Published", date(str(m, "publishedAt"))},
				{"URL", str(m, "viewerUrl")},
			}); err != nil {
				return err
			}
			if d := str(m, "description"); d != "" {
				_, err = fmt.Fprintf(a.out, "\n%s\n", output.CleanText(d))
			}
			return err
		},
	}
	jf.register(cmd)
	cmd.Flags().BoolVarP(&web, "web", "w", false, "open the model in a browser")
	passwordFlag(cmd, &passwordFile, "read the password of a protected model from `file` (\"-\" for stdin)")
	a.orgFlag(cmd, orgModelUsage)
	return cmd
}

func passwordFlag(cmd *cobra.Command, dst *string, usage string) {
	cmd.Flags().StringVar(dst, "password-file", "", usage)
}

func modelURL(uid string) string { return "https://sketchfab.com/3d-models/" + uid }

// viewerURL prefers the address reported by the API, which differs for
// organization models.
func viewerURL(m api.Object, uid string) string {
	if u := str(m, "viewerUrl"); u != "" {
		return u
	}
	return modelURL(uid)
}

// modelFields are the metadata options shared by upload and edit.
type modelFields struct {
	name, description, descriptionFile string
	license, passwordFile              string
	tags, categories                   []string
	private, inspectable               bool
	ageRestricted, ar                  bool
	// Only for organization models.
	visibility, project string
}

func (f *modelFields) register(cmd *cobra.Command) {
	fl := cmd.Flags()
	fl.StringVarP(&f.name, "name", "n", "", "model name")
	fl.StringVarP(&f.description, "description", "d", "", "description (Markdown)")
	fl.StringVarP(&f.descriptionFile, "description-file", "F", "", "read the description from `file` (\"-\" for stdin)")
	fl.StringSliceVarP(&f.tags, "tag", "t", nil, "tag slug (repeatable or comma-separated)")
	fl.StringSliceVar(&f.categories, "category", nil, "category slug (repeatable or comma-separated)")
	fl.BoolVar(&f.private, "private", false, "make the model private (paid plans)")
	fl.BoolVar(&f.inspectable, "inspectable", false, "enable the model inspector (required for downloadable models)")
	fl.BoolVar(&f.ageRestricted, "age-restricted", false, "mark the model as age-restricted")
	fl.BoolVar(&f.ar, "ar", false, "enable AR (paid plans)")
	passwordFlag(cmd, &f.passwordFile, "read the password that will protect the model from `file` (\"-\" for stdin; paid plans)")
	enumFlag(cmd, &f.visibility, "visibility", "visibility of an organization model: public, private, protected or org",
		"public", "private", "protected", "org")
	fl.StringVar(&f.project, "project", "", "project `uid` of an organization model (see 'sf org project list')")
	cmd.MarkFlagsMutuallyExclusive("description", "description-file")
}

// checkOrgFlags rejects options that the chosen kind of model does not have,
// since the API would silently ignore them.
func (a *app) checkOrgFlags(cmd *cobra.Command) error {
	if a.org == "" {
		for _, name := range []string{"visibility", "project"} {
			if cmd.Flags().Changed(name) {
				return fmt.Errorf("--%s needs --org", name)
			}
		}
		return nil
	}
	for _, name := range []string{"private", "ar", "price", "comments", "draft", "publish"} {
		if cmd.Flags().Changed(name) {
			return fmt.Errorf("--%s does not apply to organization models; see --visibility and --project", name)
		}
	}
	return nil
}

// form converts only the flags the user gave, so nothing else is overwritten.
func (f *modelFields) form(a *app, cmd *cobra.Command) (api.Form, error) {
	if err := a.checkOrgFlags(cmd); err != nil {
		return nil, err
	}
	var form api.Form
	changed := cmd.Flags().Changed
	if f.descriptionFile == "-" && f.passwordFile == "-" {
		return nil, errors.New("only one option can read from stdin")
	}
	if changed("name") {
		form.Add("name", f.name)
	}
	if changed("description-file") {
		text, err := a.readTextFile(f.descriptionFile)
		if err != nil {
			return nil, err
		}
		form.Add("description", text)
	} else if changed("description") {
		form.Add("description", f.description)
	}
	if changed("tag") && len(f.tags) == 0 {
		return nil, errEmptyList("tag")
	}
	if changed("category") && len(f.categories) == 0 {
		return nil, errEmptyList("category")
	}
	form.Add("tags", f.tags...)
	form.Add("categories", f.categories...)
	if f.license != "" {
		form.Add("license", f.license)
		if !changed("inspectable") {
			form.Add("isInspectable", "true")
		}
	}
	for _, b := range []struct {
		flag, field string
		value       bool
	}{
		{"private", "private", f.private},
		{"inspectable", "isInspectable", f.inspectable},
		{"age-restricted", "isAgeRestricted", f.ageRestricted},
		{"ar", "isArEnabled", f.ar},
	} {
		if changed(b.flag) {
			form.Add(b.field, strconv.FormatBool(b.value))
		}
	}
	password, err := a.readPassword(f.passwordFile)
	if err != nil {
		return nil, err
	}
	if password != "" {
		form.Add("password", password)
		if a.org != "" {
			if f.visibility != "" && f.visibility != "protected" {
				return nil, errors.New("a password needs --visibility protected")
			}
			f.visibility = "protected"
		}
	}
	if f.visibility != "" {
		form.Add("visibility", f.visibility)
	}
	if f.project != "" {
		form.Add("orgProject", f.project)
	}
	return form, nil
}

const licenseUsage = "license slug; this makes the model downloadable by others"

func newModelEditCmd(a *app) *cobra.Command {
	var fields modelFields
	var options viewOptions
	var comments bool
	var price int
	cmd := &cobra.Command{
		Use:   "edit MODEL",
		Short: "Change the properties of a model",
		Long: `Change the metadata and the 3D view options of a model.

Only the given options are updated; --tag and --category replace the whole list.
Metadata and view options (--shading, --background-*, --orientation-*) are sent
as two requests, metadata first.

Use 'sf model replace' to change the model file itself.`,
		Example: `  sf model edit MODEL_UID --name "New name"
  sf model edit MODEL_UID --description-file README.md --tag anime,character
  sf model edit MODEL_UID --license free-st
  sf model edit MODEL_UID --shading shadeless --background-color "#202020"
  sf model edit MODEL_UID --org my-team --visibility public`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			uid, err := api.ParseModelUID(args[0])
			if err != nil {
				return err
			}
			form, err := fields.form(a, cmd)
			if err != nil {
				return err
			}
			if cmd.Flags().Changed("comments") {
				form.Add("hasCommentsDisabled", strconv.FormatBool(!comments))
			}
			if cmd.Flags().Changed("price") {
				if price < 0 {
					return errors.New("--price must not be negative")
				}
				form.Add("price", strconv.Itoa(price))
			}
			view, err := options.form(cmd)
			if err != nil {
				return err
			}
			if len(form)+len(view) == 0 {
				return errors.New("nothing to change; see 'sf model edit --help'")
			}
			c, err := a.client(cmd.Context())
			if err != nil {
				return err
			}
			if err := c.RequireAuth(); err != nil {
				return err
			}
			if err := checkLicense(cmd.Context(), c, fields.license); err != nil {
				return err
			}
			if len(form) > 0 {
				if _, err := c.Send(cmd.Context(), http.MethodPatch, c.ModelsPath+"/"+uid, form); err != nil {
					return err
				}
			}
			if len(view) > 0 {
				if _, err := c.Send(cmd.Context(), http.MethodPatch, c.ModelsPath+"/"+uid+"/options", view); err != nil {
					if len(form) > 0 {
						err = fmt.Errorf("the metadata was updated, but the view options were not: %w", err)
					}
					return err
				}
			}
			a.log.Infof("Updated model %s", uid)
			return nil
		},
	}
	fields.register(cmd)
	licenseFlag(cmd, &fields.license, licenseUsage)
	options.register(cmd)
	cmd.Flags().IntVar(&price, "price", 0, "price for sale; needs the st or ed license")
	cmd.Flags().BoolVar(&comments, "comments", true, "allow comments")
	a.orgFlag(cmd, orgModelUsage)
	return cmd
}

func (a *app) patchModel(ctx context.Context, uid string, form api.Form) error {
	c, err := a.client(ctx)
	if err != nil {
		return err
	}
	_, err = c.Send(ctx, http.MethodPatch, "/models/"+uid, form)
	return err
}

func newModelPublishCmd(a *app, publish bool) *cobra.Command {
	use, short, done := "publish MODEL...", "Publish models", "Published"
	if !publish {
		use, short, done = "unpublish MODEL...", "Turn models back into drafts", "Unpublished"
	}
	return &cobra.Command{
		Use:   use,
		Short: short,
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			uids, err := modelUIDs(args)
			if err != nil {
				return err
			}
			for _, uid := range uids {
				form := api.Form{{Name: "isPublished", Value: strconv.FormatBool(publish)}}
				if err := a.patchModel(cmd.Context(), uid, form); err != nil {
					return err
				}
				a.log.Infof("%s %s", done, modelURL(uid))
			}
			return nil
		},
	}
}

// modelUIDs parses every argument before anything is changed, dropping repeats.
func modelUIDs(args []string) ([]string, error) {
	seen := map[string]bool{}
	var uids []string
	for _, arg := range args {
		uid, err := api.ParseModelUID(arg)
		if err != nil {
			return nil, err
		}
		if !seen[uid] {
			seen[uid] = true
			uids = append(uids, uid)
		}
	}
	return uids, nil
}

func newModelStatusCmd(a *app) *cobra.Command {
	var jf jsonFlags
	var wait waitFlags
	cmd := &cobra.Command{
		Use:   "status MODEL",
		Short: "Show the processing state of a model",
		Long: `Show the processing state of a model: PENDING, PROCESSING, SUCCEEDED or FAILED.

With --wait, a failed state makes the command exit with code 1.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			uid, err := api.ParseModelUID(args[0])
			if err != nil {
				return err
			}
			c, err := a.client(cmd.Context())
			if err != nil {
				return err
			}
			var m api.Object
			if wait.enabled {
				m, err = wait.run(cmd.Context(), a, c, uid)
			} else {
				m, err = c.Model(cmd.Context(), uid, "")
			}
			if err != nil {
				return err
			}
			state, reason := api.ProcessingState(m)
			if jf.enabled(a) {
				return jf.printOne(a, api.Object{
					"uid": uid, "name": m["name"], "processing": state, "error": reason,
					"published": a.modelStatus(m) == "PUBLISHED" || a.org != "" && str(m, "publishedAt") != "", "viewerUrl": m["viewerUrl"],
				})
			}
			if reason != "" {
				state += "\t" + output.Clean(reason)
			}
			_, err = fmt.Fprintln(a.out, state)
			return err
		},
	}
	jf.register(cmd)
	wait.register(cmd)
	a.orgFlag(cmd, orgModelUsage)
	return cmd
}

func newModelDeleteCmd(a *app) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete MODEL...",
		Short: "Delete models permanently",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			uids, err := modelUIDs(args)
			if err != nil {
				return err
			}
			c, err := a.client(cmd.Context())
			if err != nil {
				return err
			}
			if err := c.RequireAuth(); err != nil {
				return err
			}
			question := fmt.Sprintf("Permanently delete %s?", strings.Join(uids, ", "))
			if err := a.confirm(cmd.Context(), yes, question); err != nil {
				return err
			}
			for _, uid := range uids {
				if err := c.Delete(cmd.Context(), c.ModelsPath+"/"+uid, nil); err != nil {
					return err
				}
				a.log.Infof("Deleted %s", uid)
			}
			return nil
		},
	}
	yesFlag(cmd, &yes)
	a.orgFlag(cmd, "the models belong to this organization")
	return cmd
}

func yesFlag(cmd *cobra.Command, yes *bool) {
	cmd.Flags().BoolVarP(yes, "yes", "y", false, "do not ask for confirmation")
}
