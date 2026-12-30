package cmdvalidate

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	gseam "github.com/pvkarthikk/FaktriOS/internal/seams/graph"
	hseam "github.com/pvkarthikk/FaktriOS/internal/seams/harness"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	"github.com/spf13/cobra"
)

var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "cli/cmd-validate" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(cliseam.ServiceKey),
		cordis.Require(mseam.LoaderKey),
		cordis.Require(mseam.ValidatorKey),
		cordis.Require(gseam.ServiceKey),
	}
}

type validateResult struct {
	Path        string             `json:"path"`
	BayID       string             `json:"bay_id,omitempty"`
	Valid       bool               `json:"valid"`
	Diagnostics []mseam.Diagnostic `json:"diagnostics"`
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	reg, err := cordis.MustUse[cliseam.Registry](ctx, cliseam.ServiceKey)
	if err != nil {
		return err
	}
	ldr, err := cordis.MustUse[mseam.Loader](ctx, mseam.LoaderKey)
	if err != nil {
		return err
	}
	val, err := cordis.MustUse[mseam.Validator](ctx, mseam.ValidatorKey)
	if err != nil {
		return err
	}
	gs, err := cordis.MustUse[gseam.Service](ctx, gseam.ServiceKey)
	if err != nil {
		return err
	}

	var all, strict, ci bool
	var tier, manifestsGlob, format string

	cmd := &cobra.Command{
		Use:   "validate [path]",
		Short: "Validate faktri.yml against embedded Draft 2020-12 schema, security rules, and tier",
		Long: fmt.Sprintf("Validate faktri.yml against embedded Draft 2020-12 schema, security rules, and tier.\n\nSupported manifest harness types: %s\nBuilt-in stage shorthands: %s\nDefault factory-enabled harnesses: %s",
			strings.Join(hseam.SupportedManifestHarnessTypes, ", "),
			strings.Join(hseam.BuiltinStageHarnesses, ", "),
			strings.Join(hseam.DefaultAllowedHarnessTypes, ", ")),
		Args: cobra.MaximumNArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			_ = ci
			if tier != "" && tier != "v1-core" {
				return exitcode.Wrap(exitcode.Manifest, fmt.Errorf("unsupported --tier %q (expected v1-core)", tier))
			}

			var loaded []*mseam.LoadedManifest
			if all || manifestsGlob != "" {
				glob := manifestsGlob
				if glob == "" {
					glob = "**/faktri.yml"
				}
				paths, err := gs.ExpandGlob(glob)
				if err != nil {
					return exitcode.Wrap(exitcode.Manifest, err)
				}
				if len(paths) == 0 {
					return exitcode.Wrap(exitcode.Manifest, fmt.Errorf("no manifests matched pattern %q", glob))
				}
				for _, p := range paths {
					lm, err := ldr.LoadFile(p)
					if err != nil {
						return exitcode.Wrap(exitcode.Manifest, err)
					}
					loaded = append(loaded, lm)
				}
			} else {
				arg := "faktri.yml"
				if len(args) == 1 && args[0] != "" {
					arg = args[0]
				}
				info, err := os.Stat(arg)
				if err != nil {
					return exitcode.Wrap(exitcode.Manifest, fmt.Errorf("stat %q: %w", arg, err))
				}
				if info.IsDir() {
					arg = filepath.Join(arg, "faktri.yml")
				}
				lm, err := ldr.LoadFile(arg)
				if err != nil {
					return exitcode.Wrap(exitcode.Manifest, err)
				}
				loaded = []*mseam.LoadedManifest{lm}
			}

			opts := mseam.ValidateOptions{Tier: tier, Strict: strict}
			results := make([]validateResult, 0, len(loaded))
			hasErr := false
			for _, lm := range loaded {
				diags := val.Validate(lm, opts)
				valid := !mseam.HasErrors(diags)
				if !valid {
					hasErr = true
				}
				if diags == nil {
					diags = []mseam.Diagnostic{}
				}
				results = append(results, validateResult{Path: lm.Path, BayID: lm.Manifest.Bay.ID, Valid: valid, Diagnostics: diags})
			}

			var cycleErr string
			if len(loaded) > 1 {
				g, err := gs.Build(loaded)
				if err != nil {
					hasErr = true
					cycleErr = err.Error()
				} else if _, err := gs.TopoSort(g); err != nil {
					hasErr = true
					cycleErr = err.Error()
				}
			}

			outFmt := strings.ToLower(strings.TrimSpace(format))
			if reg.Flags().JSONOut {
				outFmt = "json"
			}
			if outFmt == "json" {
				payload := struct {
					Valid   bool             `json:"valid"`
					Results []validateResult `json:"results"`
					Graph   string           `json:"graph_error,omitempty"`
				}{Valid: !hasErr, Results: results, Graph: cycleErr}
				data, err := json.MarshalIndent(payload, "", "  ")
				if err != nil {
					return err
				}
				fmt.Fprintln(c.OutOrStdout(), string(data))
			} else {
				for _, r := range results {
					if r.Valid && len(r.Diagnostics) == 0 {
						fmt.Fprintf(c.OutOrStdout(), "OK: %s (%s)\n", r.Path, r.BayID)
						continue
					}
					status := "OK"
					if !r.Valid {
						status = "FAIL"
					}
					fmt.Fprintf(c.OutOrStdout(), "%s: %s\n", status, r.Path)
					for _, d := range r.Diagnostics {
						fmt.Fprintf(c.OutOrStdout(), "  [%s] (%s) %s: %s\n", strings.ToUpper(d.Severity), d.Rule, d.Path, d.Message)
					}
				}
				if cycleErr != "" {
					fmt.Fprintf(c.OutOrStdout(), "FAIL: graph: %s\n", cycleErr)
				}
			}

			if hasErr {
				return exitcode.Wrap(exitcode.Manifest, fmt.Errorf("manifest validation failed"))
			}
			return nil
		},
	}

	cmd.Flags().BoolVar(&all, "all", false, "Validate all manifests matching --manifests (default **/faktri.yml)")
	cmd.Flags().StringVar(&manifestsGlob, "manifests", "", "Glob pattern matching bay manifests")
	cmd.Flags().BoolVar(&strict, "strict", false, "Enable strict security warnings")
	cmd.Flags().StringVar(&tier, "tier", "", "Restrict manifest to scope tier (v1-core)")
	cmd.Flags().BoolVar(&ci, "ci", false, "Run statelessly in CI mode")
	cmd.Flags().StringVar(&format, "format", "text", "Output format: text or json")
	ctx.Effect(reg.RegisterCommand(cmd))
	return nil
}
