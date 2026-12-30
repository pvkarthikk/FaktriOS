// Package cmdbaycreate registers `faktri bay create --guided` with manifest writing & registration (B13, N17, P1.20).
package cmdbaycreate

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	intseam "github.com/pvkarthikk/FaktriOS/internal/seams/interview"
	ksseam "github.com/pvkarthikk/FaktriOS/internal/seams/keystore"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	policyseam "github.com/pvkarthikk/FaktriOS/internal/seams/policy"
	"github.com/spf13/cobra"
)

const cliSessionSlot = "cli.session.token"

var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "cli/cmd-bay-create" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(cliseam.ServiceKey),
		cordis.Require(intseam.ServiceKey),
		cordis.Optional(mseam.LoaderKey),
		cordis.Optional(policyseam.ServiceKey),
		cordis.Optional(authseam.ServiceKey),
		cordis.Optional(ksseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	reg, _ := cordis.MustUse[cliseam.Registry](ctx, cliseam.ServiceKey)
	eng, _ := cordis.MustUse[intseam.Engine](ctx, intseam.ServiceKey)

	parent := &cobra.Command{
		Use:   "bay",
		Short: "Create and configure bays with daemon-only repo detection (B13, N17)",
	}
	var guided, apply, register bool
	var dir, starter, name, verifyCmd, trustedBranch string
	createCmd := &cobra.Command{
		Use:   "create <bay-id>",
		Short: "Run guided setup interview using daemon repo detection and v1-core starter templates",
		Args:  cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			sess, err := eng.Start(args[0], dir, starter)
			if err != nil {
				return err
			}
			if name != "" {
				sess, _ = eng.Answer(sess.ID, "bay_name", name)
			}
			if verifyCmd != "" {
				sess, _ = eng.Answer(sess.ID, "verify_command", verifyCmd)
			}
			if trustedBranch != "" {
				sess, _ = eng.Answer(sess.ID, "trusted_branch", trustedBranch)
			}
			yml, diff, err := eng.RenderManifest(sess.ID)
			if err != nil {
				return err
			}
			writtenPath := ""
			registeredStatus := ""
			if apply || register {
				absDir, err := filepath.Abs(dir)
				if err != nil {
					return err
				}
				if err := os.MkdirAll(absDir, 0o755); err != nil {
					return err
				}
				writtenPath = filepath.Join(absDir, "faktri.yml")
				if err := os.WriteFile(writtenPath, []byte(yml), 0o644); err != nil {
					return err
				}
			}
			if register {
				ldr, hasLdr := cordis.Use[mseam.Loader](ctx, mseam.LoaderKey)
				pol, hasPol := cordis.Use[policyseam.Service](ctx, policyseam.ServiceKey)
				if !hasLdr || !hasPol {
					return fmt.Errorf("policy.service or manifest.loader unavailable to register bay")
				}
				actor := "usr_admin"
				if ks, ok := cordis.Use[ksseam.Store](ctx, ksseam.ServiceKey); ok {
					if au, ok := cordis.Use[authseam.Service](ctx, authseam.ServiceKey); ok {
						if raw, err := ks.Get(cliSessionSlot); err == nil && len(raw) > 0 {
							if s, err := au.VerifyToken(string(raw)); err == nil {
								actor = s.PrincipalID
							}
						}
					}
				}
				lm, err := ldr.LoadFile(writtenPath)
				if err != nil {
					return err
				}
				rec, pend, err := pol.RegisterBay(actor, lm)
				if err != nil {
					return err
				}
				registeredStatus = rec.Status
				if pend != nil {
					registeredStatus = "pending_admin_approval"
				}
			}
			if reg.Flags().JSONOut {
				b, _ := json.MarshalIndent(map[string]any{
					"session":           sess,
					"manifest_yml":      yml,
					"diff":              diff,
					"written_path":      writtenPath,
					"registered_status": registeredStatus,
				}, "", "  ")
				fmt.Fprintln(c.OutOrStdout(), string(b))
				return nil
			}
			fmt.Fprintf(c.OutOrStdout(), "Guided bay setup (%s, template=%s, detected=%v):\n%s",
				sess.BayID, sess.Template, sess.Detection.Languages, diff)
			if writtenPath != "" {
				fmt.Fprintf(c.OutOrStdout(), "Wrote manifest: %s\n", writtenPath)
			}
			if registeredStatus != "" {
				fmt.Fprintf(c.OutOrStdout(), "Registered bay %s (status=%s)\n", sess.BayID, registeredStatus)
			}
			return nil
		},
	}
	createCmd.Flags().BoolVar(&guided, "guided", true, "Use daemon-only repo detection and guided starter template")
	createCmd.Flags().StringVar(&dir, "dir", ".", "Repository directory to inspect via daemon")
	createCmd.Flags().StringVar(&starter, "starter", "", "Starter template (node-api, go-service, rust-cli)")
	createCmd.Flags().StringVar(&name, "name", "", "Display name for the bay")
	createCmd.Flags().StringVar(&verifyCmd, "verify-cmd", "", "Override verify stage command")
	createCmd.Flags().StringVar(&trustedBranch, "trusted-branch", "main", "Trusted branch name")
	createCmd.Flags().BoolVar(&apply, "apply", false, "Write validated faktri.yml into --dir")
	createCmd.Flags().BoolVar(&register, "register", false, "Write faktri.yml and register the bay with the factory daemon")

	parent.AddCommand(createCmd)
	ctx.Effect(reg.RegisterCommand(parent))
	return nil
}
