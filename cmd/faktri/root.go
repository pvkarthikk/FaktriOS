package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	"github.com/pvkarthikk/FaktriOS/internal/graph"
	"github.com/pvkarthikk/FaktriOS/internal/manifest"
	"github.com/spf13/cobra"
)

const zeroDependentsNotice = "0 dependent bays found in the checked-out manifests. In multi-repo setups, --ci mode only sees manifests present in the workspace; check out dependent repositories (matched by --manifests) so their contracts are checked (T2)."

type globalFlags struct {
	home    string
	jsonOut bool
	verbose bool
	noColor bool
}

func newRootCmd() *cobra.Command {
	gf := &globalFlags{}
	cmd := &cobra.Command{
		Use:           "faktri",
		Short:         "FaktriOS — decentralized software factory CLI",
		Long:          "FaktriOS validates bay manifests, checks typed cross-repo contracts, previews delivery cascades, and (in later phases) orchestrates multi-bay assembly lines.",
		SilenceUsage:  true,
		SilenceErrors: true,
	}

	pf := cmd.PersistentFlags()
	pf.StringVar(&gf.home, "home", "", "Override FaktriOS home directory (default ~/.faktri)")
	pf.BoolVar(&gf.jsonOut, "json", false, "Emit machine-readable JSON output")
	pf.BoolVar(&gf.verbose, "verbose", false, "Enable verbose diagnostics")
	pf.BoolVar(&gf.noColor, "no-color", false, "Disable colored output")

	cmd.AddCommand(
		newVersionCmd(gf),
		newInitCmd(gf),
		newValidateCmd(gf),
		newGraphCmd(gf),
		newCheckContractsCmd(gf),
		newPlanCmd(gf),
		newImpactCmd(gf),
	)
	return cmd
}

func loadManifestsFromGlob(pattern string) ([]*manifest.LoadedManifest, error) {
	paths, err := graph.ExpandGlob(pattern)
	if err != nil {
		return nil, exitcode.Wrap(exitcode.Manifest, err)
	}
	if len(paths) == 0 {
		return nil, exitcode.Wrap(exitcode.Manifest, fmt.Errorf("no manifests matched pattern %q", pattern))
	}
	out := make([]*manifest.LoadedManifest, 0, len(paths))
	for _, p := range paths {
		lm, err := manifest.LoadFile(p)
		if err != nil {
			return nil, exitcode.Wrap(exitcode.Manifest, err)
		}
		out = append(out, lm)
	}
	return out, nil
}

func resolveManifestPath(arg string) (string, error) {
	if arg == "" {
		arg = "faktri.yml"
	}
	info, err := os.Stat(arg)
	if err != nil {
		return "", exitcode.Wrap(exitcode.Manifest, fmt.Errorf("stat %q: %w", arg, err))
	}
	if info.IsDir() {
		arg = filepath.Join(arg, "faktri.yml")
	}
	return arg, nil
}

func isCountsOnly(flag bool, provider *manifest.LoadedManifest) bool {
	if flag {
		return true
	}
	if provider != nil && provider.Manifest.Bay.ImpactComment != nil && provider.Manifest.Bay.ImpactComment.Visibility == "counts-only" {
		return true
	}
	return false
}
