package main

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	"github.com/pvkarthikk/FaktriOS/internal/graph"
	"github.com/pvkarthikk/FaktriOS/internal/manifest"
	"github.com/spf13/cobra"
)

type validateResult struct {
	Path        string                `json:"path"`
	BayID       string                `json:"bay_id,omitempty"`
	Valid       bool                  `json:"valid"`
	Diagnostics []manifest.Diagnostic `json:"diagnostics"`
}

func newValidateCmd(gf *globalFlags) *cobra.Command {
	var all bool
	var strict bool
	var tier string
	var ci bool
	var manifestsGlob string
	var format string

	cmd := &cobra.Command{
		Use:   "validate [path]",
		Short: "Validate faktri.yml against embedded Draft 2020-12 schema, security rules, and tier",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_ = ci // Phase 1 validate is always stateless/offline
			if tier != "" && tier != "v1-core" {
				return exitcode.Wrap(exitcode.Manifest, fmt.Errorf("unsupported --tier %q (expected v1-core)", tier))
			}

			var loaded []*manifest.LoadedManifest
			if all || manifestsGlob != "" {
				glob := manifestsGlob
				if glob == "" {
					glob = "**/faktri.yml"
				}
				lms, err := loadManifestsFromGlob(glob)
				if err != nil {
					return err
				}
				loaded = lms
			} else {
				arg := ""
				if len(args) == 1 {
					arg = args[0]
				}
				p, err := resolveManifestPath(arg)
				if err != nil {
					return err
				}
				lm, err := manifest.LoadFile(p)
				if err != nil {
					return exitcode.Wrap(exitcode.Manifest, err)
				}
				loaded = []*manifest.LoadedManifest{lm}
			}

			opts := manifest.ValidateOptions{Tier: tier, Strict: strict}
			results := make([]validateResult, 0, len(loaded))
			hasErr := false
			for _, lm := range loaded {
				diags := manifest.Validate(lm, opts)
				valid := !manifest.HasErrors(diags)
				if !valid {
					hasErr = true
				}
				if diags == nil {
					diags = []manifest.Diagnostic{}
				}
				results = append(results, validateResult{
					Path:        lm.Path,
					BayID:       lm.Manifest.Bay.ID,
					Valid:       valid,
					Diagnostics: diags,
				})
			}

			var cycleErr string
			if len(loaded) > 1 {
				g, err := graph.Build(loaded)
				if err != nil {
					hasErr = true
					cycleErr = err.Error()
				} else if _, err := graph.TopoSort(g); err != nil {
					hasErr = true
					cycleErr = err.Error()
				}
			}

			outFmt := strings.ToLower(strings.TrimSpace(format))
			if gf.jsonOut {
				outFmt = "json"
			}
			if outFmt == "json" {
				payload := struct {
					Valid   bool             `json:"valid"`
					Results []validateResult `json:"results"`
					Graph   string           `json:"graph_error,omitempty"`
				}{
					Valid:   !hasErr,
					Results: results,
					Graph:   cycleErr,
				}
				data, err := json.MarshalIndent(payload, "", "  ")
				if err != nil {
					return err
				}
				fmt.Fprintln(cmd.OutOrStdout(), string(data))
			} else {
				for _, r := range results {
					if r.Valid && len(r.Diagnostics) == 0 {
						fmt.Fprintf(cmd.OutOrStdout(), "OK: %s (%s)\n", r.Path, r.BayID)
						continue
					}
					status := "OK"
					if !r.Valid {
						status = "FAIL"
					}
					fmt.Fprintf(cmd.OutOrStdout(), "%s: %s\n", status, r.Path)
					for _, d := range r.Diagnostics {
						fmt.Fprintf(cmd.OutOrStdout(), "  [%s] (%s) %s: %s\n", strings.ToUpper(d.Severity), d.Rule, d.Path, d.Message)
					}
				}
				if cycleErr != "" {
					fmt.Fprintf(cmd.OutOrStdout(), "FAIL: graph: %s\n", cycleErr)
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
	cmd.Flags().BoolVar(&ci, "ci", false, "Run statelessly in CI mode (default in Phase 1)")
	cmd.Flags().StringVar(&format, "format", "text", "Output format: text or json")
	return cmd
}
