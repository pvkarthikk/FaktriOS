package main

import (
	"encoding/json"
	"fmt"

	"github.com/pvkarthikk/FaktriOS/internal/version"
	"github.com/spf13/cobra"
)

func newVersionCmd(gf *globalFlags) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print FaktriOS version metadata",
		RunE: func(cmd *cobra.Command, _ []string) error {
			info := version.Current()
			if gf.jsonOut {
				data, err := json.MarshalIndent(info, "", "  ")
				if err != nil {
					return err
				}
				fmt.Fprintln(cmd.OutOrStdout(), string(data))
				return nil
			}
			fmt.Fprintf(cmd.OutOrStdout(), "faktri %s (commit %s, built %s, %s, %s)\n",
				info.Version, info.Commit, info.BuildDate, info.GoVersion, info.Platform)
			return nil
		},
	}
}
