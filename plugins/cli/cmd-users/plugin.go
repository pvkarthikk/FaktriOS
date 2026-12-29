package cmdusers

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	ksseam "github.com/pvkarthikk/FaktriOS/internal/seams/keystore"
	"github.com/spf13/cobra"
)

const cliSessionSlot = "cli.session.token"

var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "cli/cmd-users" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(cliseam.ServiceKey),
		cordis.Require(authseam.ServiceKey),
		cordis.Require(ksseam.ServiceKey),
	}
}

func requireAdmin(authSvc authseam.Service, ks ksseam.Store) (authseam.Session, error) {
	raw, err := ks.Get(cliSessionSlot)
	if err != nil || len(raw) == 0 {
		return authseam.Session{}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("not logged in; run 'faktri login'"))
	}
	sess, err := authSvc.VerifyToken(string(raw))
	if err != nil {
		return authseam.Session{}, err
	}
	ok, err := authSvc.CheckRole(sess.PrincipalID, authseam.RoleAdmin, "factory", "*")
	if err != nil || !ok {
		return authseam.Session{}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("admin role required"))
	}
	return sess, nil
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

	parent := &cobra.Command{
		Use:   "users",
		Short: "Admin-only principal, scoped RBAC role, and external ID management (S1, N7)",
	}

	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List principals and role bindings",
		RunE: func(c *cobra.Command, _ []string) error {
			if _, err := requireAdmin(authSvc, ks); err != nil {
				return err
			}
			users, err := authSvc.ListUsers()
			if err != nil {
				return err
			}
			if reg.Flags().JSONOut {
				b, _ := json.MarshalIndent(users, "", "  ")
				fmt.Fprintln(c.OutOrStdout(), string(b))
				return nil
			}
			for _, u := range users {
				fmt.Fprintf(c.OutOrStdout(), "%s (%s)\n", u.ID, u.Kind)
				for _, b := range u.Bindings {
					fmt.Fprintf(c.OutOrStdout(), "  - %s on %s:%s\n", b.Role, b.ScopeType, b.ScopeID)
				}
			}
			return nil
		},
	}

	var addRole string
	addCmd := &cobra.Command{
		Use:   "add <id>",
		Short: "Add a principal with a factory-level role",
		Args:  cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			sess, err := requireAdmin(authSvc, ks)
			if err != nil {
				return err
			}
			if err := authSvc.AddUser(sess.PrincipalID, args[0], args[0], authseam.Role(addRole)); err != nil {
				return err
			}
			fmt.Fprintf(c.OutOrStdout(), "Added %s with role %s\n", args[0], addRole)
			return nil
		},
	}
	addCmd.Flags().StringVar(&addRole, "role", "viewer", "Role: viewer, operator, approver, admin")

	var grantRole, grantBay, grantEnv string
	grantCmd := &cobra.Command{
		Use:   "grant <id>",
		Short: "Grant a factory, bay, or environment-scoped role (N7)",
		Args:  cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			sess, err := requireAdmin(authSvc, ks)
			if err != nil {
				return err
			}
			scopeType, scopeID := "factory", "*"
			if grantEnv != "" {
				scopeType, scopeID = "environment", grantEnv
			} else if grantBay != "" {
				scopeType, scopeID = "bay", grantBay
			}
			if err := authSvc.GrantRole(sess.PrincipalID, args[0], authseam.Role(grantRole), scopeType, scopeID); err != nil {
				return err
			}
			fmt.Fprintf(c.OutOrStdout(), "Granted %s to %s on %s:%s\n", grantRole, args[0], scopeType, scopeID)
			return nil
		},
	}
	grantCmd.Flags().StringVar(&grantRole, "role", "", "Role: viewer, operator, approver, admin")
	grantCmd.Flags().StringVar(&grantBay, "bay", "", "Scope to a single bay ID")
	grantCmd.Flags().StringVar(&grantEnv, "env", "", "Scope to a bay/environment (<bay>/<env>)")
	_ = grantCmd.MarkFlagRequired("role")

	var revRole, revBay, revEnv string
	revokeCmd := &cobra.Command{
		Use:   "revoke <id>",
		Short: "Revoke a scoped role binding",
		Args:  cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			sess, err := requireAdmin(authSvc, ks)
			if err != nil {
				return err
			}
			scopeType, scopeID := "factory", "*"
			if revEnv != "" {
				scopeType, scopeID = "environment", revEnv
			} else if revBay != "" {
				scopeType, scopeID = "bay", revBay
			}
			if err := authSvc.RevokeRole(sess.PrincipalID, args[0], authseam.Role(revRole), scopeType, scopeID); err != nil {
				return err
			}
			fmt.Fprintf(c.OutOrStdout(), "Revoked %s from %s on %s:%s\n", revRole, args[0], scopeType, scopeID)
			return nil
		},
	}
	revokeCmd.Flags().StringVar(&revRole, "role", "", "Role to revoke")
	revokeCmd.Flags().StringVar(&revBay, "bay", "", "Bay scope")
	revokeCmd.Flags().StringVar(&revEnv, "env", "", "Environment scope")
	_ = revokeCmd.MarkFlagRequired("role")

	linkCmd := &cobra.Command{
		Use:   "link-chat <id> <provider:uid>",
		Short: "Map a chat or Git external user ID to a principal (S1, R13)",
		Args:  cobra.ExactArgs(2),
		RunE: func(c *cobra.Command, args []string) error {
			sess, err := requireAdmin(authSvc, ks)
			if err != nil {
				return err
			}
			parts := strings.SplitN(args[1], ":", 2)
			if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
				return exitcode.Wrap(exitcode.Manifest, fmt.Errorf("expected <provider>:<uid>, got %q", args[1]))
			}
			if err := authSvc.LinkExternalID(sess.PrincipalID, args[0], parts[0], parts[1]); err != nil {
				return err
			}
			fmt.Fprintf(c.OutOrStdout(), "Linked %s to %s\n", args[1], args[0])
			return nil
		},
	}

	rmCmd := &cobra.Command{
		Use:   "rm <id>",
		Short: "Remove a principal",
		Args:  cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			sess, err := requireAdmin(authSvc, ks)
			if err != nil {
				return err
			}
			if err := authSvc.RemoveUser(sess.PrincipalID, args[0]); err != nil {
				return err
			}
			fmt.Fprintf(c.OutOrStdout(), "Removed principal %s\n", args[0])
			return nil
		},
	}

	parent.AddCommand(listCmd, addCmd, grantCmd, revokeCmd, linkCmd, rmCmd)
	ctx.Effect(reg.RegisterCommand(parent))
	return nil
}
