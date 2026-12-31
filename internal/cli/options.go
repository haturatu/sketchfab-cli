package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"

	"github.com/spf13/cobra"

	"github.com/haturatu/sketchfab-cli/internal/api"
)

var (
	colorPattern = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	// refPattern keeps UIDs from changing the request path.
	refPattern = regexp.MustCompile(`^[0-9A-Za-z_-]+$`)
)

// viewOptions are the 3D settings behind /models/{uid}/options.
type viewOptions struct {
	shading                   string
	color, image, environment string
	transparent               bool
	axis, matrix              []float64
	angle                     float64
}

func (o *viewOptions) register(cmd *cobra.Command) {
	fl := cmd.Flags()
	enumFlag(cmd, &o.shading, "shading", "shading: lit or shadeless", "lit", "shadeless")
	fl.StringVar(&o.color, "background-color", "", "background `color`, such as #ffffff")
	fl.StringVar(&o.image, "background-image", "", "background image `uid` (see 'sf asset list background')")
	fl.StringVar(&o.environment, "background-environment", "", "background environment `uid` (see 'sf asset list environment')")
	fl.BoolVar(&o.transparent, "background-transparent", false, "transparent background")
	fl.Float64SliceVar(&o.axis, "orientation-axis", nil, "rotation axis as `x,y,z`; needs --orientation-angle")
	fl.Float64Var(&o.angle, "orientation-angle", 0, "rotation angle around --orientation-axis")
	fl.Float64SliceVar(&o.matrix, "orientation-matrix", nil, "orientation as 16 comma-separated `numbers` of a 4x4 matrix")
	cmd.MarkFlagsMutuallyExclusive("background-color", "background-image", "background-environment", "background-transparent")
	cmd.MarkFlagsRequiredTogether("orientation-axis", "orientation-angle")
	cmd.MarkFlagsMutuallyExclusive("orientation-axis", "orientation-matrix")
}

// json encodes the given options as the single form field that uploads take,
// or returns "" when there are none.
func (o *viewOptions) json(cmd *cobra.Command) (string, error) {
	form, err := o.form(cmd)
	if err != nil || len(form) == 0 {
		return "", err
	}
	options := map[string]any{}
	for _, f := range form {
		options[f.Name] = f.Value
		if f.Name != "shading" {
			options[f.Name] = json.RawMessage(f.Value)
		}
	}
	data, err := json.Marshal(options)
	return string(data), err
}

// form encodes the given options. Backgrounds and orientations are JSON
// objects inside form fields.
func (o *viewOptions) form(cmd *cobra.Command) (api.Form, error) {
	var form api.Form
	changed := cmd.Flags().Changed
	if o.shading != "" {
		form.Add("shading", o.shading)
	}
	addJSON := func(name string, value any) error {
		data, err := json.Marshal(value)
		form.Add(name, string(data))
		return err
	}
	var background api.Object
	switch {
	case changed("background-color"):
		if !colorPattern.MatchString(o.color) {
			return nil, fmt.Errorf("invalid color %q; use the form #rrggbb", o.color)
		}
		background = api.Object{"color": o.color}
	case changed("background-image"):
		background = api.Object{"image": o.image}
	case changed("background-environment"):
		background = api.Object{"environment": o.environment}
	case changed("background-transparent"):
		if !o.transparent {
			return nil, errors.New("choose another background instead of --background-transparent=false")
		}
		background = api.Object{"transparent": 1}
	}
	if background != nil {
		if err := addJSON("background", background); err != nil {
			return nil, err
		}
	}
	var orientation api.Object
	switch {
	case changed("orientation-axis"):
		if len(o.axis) != 3 {
			return nil, errors.New("--orientation-axis needs 3 numbers")
		}
		orientation = api.Object{"axis": o.axis, "angle": o.angle}
	case changed("orientation-matrix"):
		if len(o.matrix) != 16 {
			return nil, errors.New("--orientation-matrix needs 16 numbers")
		}
		orientation = api.Object{"matrix": o.matrix}
	}
	if orientation != nil {
		if err := addJSON("orientation", orientation); err != nil {
			return nil, err
		}
	}
	return form, nil
}
