package main

import (
	"fmt"

	"github.com/pvkarthikk/FaktriOS/internal/manifest"
	"github.com/spf13/cobra"
)

func newInitCmd(_ *globalFlags) *cobra.Command {
	var bayID string
	var templateName string

	cmd := &cobra.Command{
		Use:   "init [dir]",
		Short: "Scaffold a valid v1-core faktri.yml and .faktri/outputs/ directory",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir := "."
			if len(args) == 1 {
				dir = args[0]
			}
			target, err := manifest.InitBay(dir, bayID, templateName)
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Initialized FaktriOS bay manifest at %s\n", target)
			return nil
		},
	}
	cmd.Flags().StringVar(&bayID, "bay", "", "Bay ID slug (defaults to directory name)")
	cmd.Flags().StringVar(&templateName, "template", "", "Starter verify preset (go, node, python)")
	return cmd
}
