package cmdregister

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	ksseam "github.com/pvkarthikk/FaktriOS/internal/seams/keystore"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	policyseam "github.com/pvkarthikk/FaktriOS/internal/seams/policy"
	"github.com/spf13/cobra"
)

const cliSessionSlot = "cli.session.token"

var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "cli/cmd-register" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(cliseam.ServiceKey),
		cordis.Require(authseam.ServiceKey),
		cordis.Require(ksseam.ServiceKey),
		cordis.Require(mseam.LoaderKey),
		cordis.Require(mseam.ValidatorKey),
		cordis.Require(policyseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	reg, err := cordis.MustUse[cliseam.Registry](ctx, cliseam.ServiceKey)
	if err != nil {
		return err
	}
	authSvc, err := cordis.MustUse[authseam.Service](ctx, authseam.ServiceKey)
	if err != nil {
		return err
	}
	ks, err := cordis.MustUse[ksseam.Store](ctx, ksseam.ServiceKey)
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
	pol, err := cordis.MustUse[policyseam.Service](ctx, policyseam.ServiceKey)
	if err != nil {
		return err
	}

	cmd := &cobra.Command{
		Use:   "register [path]",
		Short: "Register a Bay; manifests exceeding Safe Defaults pause in pending_admin_approval (N8)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			raw, err := ks.Get(cliSessionSlot)
			if err != nil || len(raw) == 0 {
				return exitcode.Wrap(exitcode.Auth, fmt.Errorf("not logged in; run 'faktri login'"))
			}
			sess, err := authSvc.VerifyToken(string(raw))
			if err != nil {
				return err
			}
			ok, err := authSvc.CheckRole(sess.PrincipalID, authseam.RoleOperator, "factory", "*")
			if err != nil || !ok {
				return exitcode.Wrap(exitcode.Auth, fmt.Errorf("operator role required to register a bay"))
			}

			target := "faktri.yml"
			if len(args) == 1 && args[0] != "" {
				target = args[0]
			}
			if info, err := os.Stat(target); err == nil && info.IsDir() {
				target = filepath.Join(target, "faktri.yml")
			}
			lm, err := ldr.LoadFile(target)
			if err != nil {
				return exitcode.Wrap(exitcode.Manifest, err)
			}
			if diags := val.Validate(lm, mseam.ValidateOptions{}); mseam.HasErrors(diags) {
				return exitcode.Wrap(exitcode.Manifest, fmt.Errorf("manifest invalid: %s (%s)", diags[0].Message, diags[0].Path))
			}

			rec, pending, err := pol.RegisterBay(sess.PrincipalID, lm)
			if err != nil {
				return err
			}
			if reg.Flags().JSONOut {
				b, _ := json.MarshalIndent(map[string]any{"bay": rec, "pending_approval": pending}, "", "  ")
				fmt.Fprintln(c.OutOrStdout(), string(b))
				return nil
			}
			fmt.Fprintf(c.OutOrStdout(), "Registered bay %s (status=%s)\n", rec.ID, rec.Status)
			if pending != nil {
				fmt.Fprintf(c.OutOrStdout(), "Pending admin approval (%s): %d escalation(s) above Safe Defaults — run 'faktri policy approve %s'\n", pending.ID, len(pending.Escalations), rec.ID)
			}
			return nil
		},
	}
	ctx.Effect(reg.RegisterCommand(cmd))
	return nil
}
