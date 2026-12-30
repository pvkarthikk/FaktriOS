// Package cmdops registers Phase 6 CLI commands: withdraw, rollout, promote, doctor, backup, data purge, and mcp.
package cmdops

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	bkseam "github.com/pvkarthikk/FaktriOS/internal/seams/backup"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	docseam "github.com/pvkarthikk/FaktriOS/internal/seams/doctor"
	envseam "github.com/pvkarthikk/FaktriOS/internal/seams/env"
	ksseam "github.com/pvkarthikk/FaktriOS/internal/seams/keystore"
	mcpseam "github.com/pvkarthikk/FaktriOS/internal/seams/mcp"
	rlseam "github.com/pvkarthikk/FaktriOS/internal/seams/rollout"
	wdseam "github.com/pvkarthikk/FaktriOS/internal/seams/withdraw"
	"github.com/spf13/cobra"
)

const cliSessionSlot = "cli.session.token"

var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "cli/cmd-ops" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(cliseam.ServiceKey),
		cordis.Require(authseam.ServiceKey),
		cordis.Require(ksseam.ServiceKey),
		cordis.Require(wdseam.ServiceKey),
		cordis.Require(rlseam.ServiceKey),
		cordis.Require(envseam.ServiceKey),
		cordis.Require(docseam.ServiceKey),
		cordis.Require(bkseam.ServiceKey),
		cordis.Require(mcpseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	reg, _ := cordis.MustUse[cliseam.Registry](ctx, cliseam.ServiceKey)
	authSvc, _ := cordis.MustUse[authseam.Service](ctx, authseam.ServiceKey)
	ks, _ := cordis.MustUse[ksseam.Store](ctx, ksseam.ServiceKey)
	wd, _ := cordis.MustUse[wdseam.Service](ctx, wdseam.ServiceKey)
	rl, _ := cordis.MustUse[rlseam.Engine](ctx, rlseam.ServiceKey)
	envP, _ := cordis.MustUse[envseam.Promoter](ctx, envseam.ServiceKey)
	doc, _ := cordis.MustUse[docseam.Service](ctx, docseam.ServiceKey)
	bk, _ := cordis.MustUse[bkseam.Service](ctx, bkseam.ServiceKey)
	mcpSrv, _ := cordis.MustUse[mcpseam.Server](ctx, mcpseam.ServiceKey)

	currentActor := func() (string, authseam.Role, error) {
		raw, err := ks.Get(cliSessionSlot)
		if err != nil || len(raw) == 0 {
			return "", "", exitcode.Wrap(exitcode.Auth, fmt.Errorf("not logged in; run 'faktri login'"))
		}
		sess, err := authSvc.VerifyToken(string(raw))
		if err != nil {
			return "", "", err
		}
		return sess.PrincipalID, sess.Role, nil
	}

	// 1. faktri withdraw <bay> <handoff-id>
	var wdReason string
	withdrawCmd := &cobra.Command{
		Use:   "withdraw <bay-id> <handoff-id>",
		Short: "Withdraw a released handoff from its originating bay and trigger rollbacks (F7, N11)",
		Args:  cobra.ExactArgs(2),
		RunE: func(c *cobra.Command, args []string) error {
			actor, _, err := currentActor()
			if err != nil {
				return err
			}
			res, err := wd.Withdraw(args[0], args[1], actor, wdReason)
			if err != nil {
				return err
			}
			if reg.Flags().JSONOut {
				b, _ := json.MarshalIndent(res, "", "  ")
				fmt.Fprintln(c.OutOrStdout(), string(b))
				return nil
			}
			fmt.Fprintf(c.OutOrStdout(), "Withdrew %s (withdraw_handoff=%s, canceled=%d, rollbacks=%d)\n",
				res.TargetHandoffID, res.WithdrawHandoffID, len(res.CanceledRuns), len(res.RollbackRuns))
			return nil
		},
	}
	withdrawCmd.Flags().StringVar(&wdReason, "reason", "operator_withdraw", "Reason for withdrawal")

	// 2. faktri rollout status/advance/pause/withdraw
	rolloutCmd := &cobra.Command{Use: "rollout", Short: "Manage staged wave rollouts (G7)"}
	rolloutCmd.AddCommand(&cobra.Command{
		Use:   "status <rollout-id>",
		Short: "Show staged rollout status",
		Args:  cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			st, err := rl.Status(args[0])
			if err != nil || st == nil {
				return fmt.Errorf("rollout %q not found", args[0])
			}
			b, _ := json.MarshalIndent(st, "", "  ")
			fmt.Fprintln(c.OutOrStdout(), string(b))
			return nil
		},
	})
	rolloutCmd.AddCommand(&cobra.Command{
		Use:   "continue <rollout-id>",
		Short: "Advance a manual staged rollout to its next wave (operator+)",
		Args:  cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			actor, _, err := currentActor()
			if err != nil {
				return err
			}
			cfg, ok := rl.(rlseam.Configurer)
			if !ok {
				return fmt.Errorf("rollout engine does not support manual continue")
			}
			st, err := cfg.Continue(args[0], actor)
			if err != nil {
				return err
			}
			b, _ := json.MarshalIndent(st, "", "  ")
			fmt.Fprintln(c.OutOrStdout(), string(b))
			return nil
		},
	})

	// 3. faktri promote <bay-id> [run-id|commit] --to <env> [--ref <commit-or-run>]
	var toEnv, ref string
	promoteCmd := &cobra.Command{
		Use:   "promote <bay-id> [run-id|commit]",
		Short: "Promote a verified release across environments (F12)",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(c *cobra.Command, args []string) error {
			actor, _, err := currentActor()
			if err != nil {
				return err
			}
			targetRef := ref
			if len(args) == 2 && strings.TrimSpace(args[1]) != "" {
				if !c.Flags().Changed("ref") || targetRef == "" {
					targetRef = strings.TrimSpace(args[1])
				}
			}
			st, err := envP.Promote(args[0], targetRef, toEnv, actor)
			if err != nil {
				return err
			}
			if reg.Flags().JSONOut {
				b, _ := json.MarshalIndent(st, "", "  ")
				fmt.Fprintln(c.OutOrStdout(), string(b))
				return nil
			}
			fmt.Fprintf(c.OutOrStdout(), "Promoted %s (%s) to %s\n", st.BayID, st.CommitOrRun, st.Environment)
			return nil
		},
	}
	promoteCmd.Flags().StringVar(&toEnv, "to", "production", "Target environment")
	promoteCmd.Flags().StringVar(&ref, "ref", "", "Commit or run ID to promote")

	// 4. faktri doctor [--fix]
	var docFix bool
	doctorCmd := &cobra.Command{
		Use:   "doctor",
		Short: "Run parallel diagnostic health checks across all active Cordis plugins (F15)",
		RunE: func(c *cobra.Command, _ []string) error {
			findings, err := doc.Run(docFix)
			if err != nil {
				return err
			}
			if reg.Flags().JSONOut {
				b, _ := json.MarshalIndent(findings, "", "  ")
				fmt.Fprintln(c.OutOrStdout(), string(b))
				return nil
			}
			for _, f := range findings {
				fmt.Fprintf(c.OutOrStdout(), "[%s] %s/%s: %s\n", f.Status, f.Plugin, f.Check, f.Message)
			}
			return nil
		},
	}
	doctorCmd.Flags().BoolVar(&docFix, "fix", false, "Automatically repair safe issues such as orphaned worktrees")

	// 5. faktri backup create / restore (N20, R16)
	backupCmd := &cobra.Command{Use: "backup", Short: "Encrypted admin-only backup and audited restore (N20, R16)"}
	var bkOut, bkPass string
	bkCreate := &cobra.Command{
		Use:   "create",
		Short: "Create an Argon2id + AES-256-GCM encrypted backup archive",
		RunE: func(c *cobra.Command, _ []string) error {
			actor, _, err := currentActor()
			if err != nil {
				return err
			}
			res, err := bk.Create(bkOut, bkPass, actor)
			if err != nil {
				return err
			}
			if reg.Flags().JSONOut {
				b, _ := json.MarshalIndent(res, "", "  ")
				fmt.Fprintln(c.OutOrStdout(), string(b))
				return nil
			}
			fmt.Fprintf(c.OutOrStdout(), "Backup created: %s (epoch=%d, sha256=%s)\n", res.Path, res.Epoch, res.SHA256[:12])
			return nil
		},
	}
	bkCreate.Flags().StringVarP(&bkOut, "out", "o", "faktri-backup.enc", "Output archive path")
	bkCreate.Flags().StringVar(&bkPass, "passphrase", "", "Encryption passphrase")
	_ = bkCreate.MarkFlagRequired("passphrase")

	var rsPass string
	var rsDry, rsConfirm bool
	bkRestore := &cobra.Command{
		Use:   "restore <archive-file>",
		Short: "Dry-run or apply an encrypted backup restore with epoch bump (N20, R16)",
		Args:  cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			actor, _, err := currentActor()
			if err != nil {
				return err
			}
			res, err := bk.Restore(args[0], rsPass, actor, bkseam.RestoreOptions{
				DryRun:               rsDry,
				ConfirmStateRollback: rsConfirm,
			})
			if err != nil {
				return err
			}
			if reg.Flags().JSONOut {
				b, _ := json.MarshalIndent(res, "", "  ")
				fmt.Fprintln(c.OutOrStdout(), string(b))
				return nil
			}
			fmt.Fprintf(c.OutOrStdout(), "Restore (dry_run=%v, applied=%v, epoch=%d->%d, role_diffs=%d, baseline_diffs=%d)\n",
				res.DryRun, res.Applied, res.PreviousEpoch, res.NewEpoch, len(res.RoleDiffs), len(res.BaselineDiffs))
			return nil
		},
	}
	bkRestore.Flags().StringVar(&rsPass, "passphrase", "", "Decryption passphrase")
	bkRestore.Flags().BoolVar(&rsDry, "dry-run", false, "Preview role and baseline diffs without mutating state")
	bkRestore.Flags().BoolVar(&rsConfirm, "confirm-state-rollback", false, "Confirm restoring older state and bumping restore epoch")
	_ = bkRestore.MarkFlagRequired("passphrase")
	backupCmd.AddCommand(bkCreate, bkRestore)

	// 6. faktri data purge --scope <logs|runs|chat|memory|all> (S12)
	dataCmd := &cobra.Command{Use: "data", Short: "Data retention and secure purge (S12)"}
	var purgeScope string
	purgeCmd := &cobra.Command{
		Use:   "purge",
		Short: "Securely purge scoped data with PRAGMA secure_delete=ON + VACUUM",
		RunE: func(c *cobra.Command, _ []string) error {
			actor, _, err := currentActor()
			if err != nil {
				return err
			}
			res, err := bk.Purge(purgeScope, actor)
			if err != nil {
				return err
			}
			if reg.Flags().JSONOut {
				b, _ := json.MarshalIndent(res, "", "  ")
				fmt.Fprintln(c.OutOrStdout(), string(b))
				return nil
			}
			fmt.Fprintf(c.OutOrStdout(), "Purged scope=%s (rows=%d, vacuumed=%v)\n", res.Scope, res.RowsDeleted, res.Vacuumed)
			return nil
		},
	}
	purgeCmd.Flags().StringVar(&purgeScope, "scope", "logs", "Scope: logs, runs, chat, memory, all")
	dataCmd.AddCommand(purgeCmd)

	// 7. faktri mcp tools / serve (F18, N2)
	var mcpStdio bool
	var mcpBay string
	mcpCmd := &cobra.Command{Use: "mcp", Short: "Sealed operator-capped MCP server (F18, N2)"}
	mcpServeCmd := &cobra.Command{
		Use:   "serve",
		Short: "Serve JSON-RPC 2.0 MCP over stdio (capped at operator role)",
		RunE: func(c *cobra.Command, _ []string) error {
			_ = mcpStdio
			sc := bufio.NewScanner(c.InOrStdin())
			sc.Buffer(make([]byte, 64*1024), 10*1024*1024)
			for sc.Scan() {
				line := strings.TrimSpace(sc.Text())
				if line == "" {
					continue
				}
				if mcpBay != "" {
					var req map[string]any
					if json.Unmarshal([]byte(line), &req) == nil {
						if method, _ := req["method"].(string); method == "tools/call" {
							params, _ := req["params"].(map[string]any)
							if params != nil {
								args, _ := params["arguments"].(map[string]any)
								if args == nil {
									args = map[string]any{}
								}
								if target, _ := args["bay_id"].(string); target != "" && target != mcpBay {
									errResp, _ := json.Marshal(map[string]any{
										"jsonrpc": "2.0",
										"id":      req["id"],
										"error":   map[string]any{"code": -32003, "message": fmt.Sprintf("MCP session scoped to bay %q; access to %q denied (S3)", mcpBay, target)},
									})
									fmt.Fprintln(c.OutOrStdout(), string(errResp))
									continue
								}
								if target, _ := args["bay_id"].(string); target == "" {
									args["bay_id"] = mcpBay
									params["arguments"] = args
									req["params"] = params
									if updated, err := json.Marshal(req); err == nil {
										line = string(updated)
									}
								}
							}
						}
					}
				}
				resp, err := mcpSrv.HandleJSONRPC("operator", []byte(line))
				if err != nil {
					errResp, _ := json.Marshal(map[string]any{
						"jsonrpc": "2.0",
						"id":      nil,
						"error":   map[string]any{"code": -32700, "message": err.Error()},
					})
					fmt.Fprintln(c.OutOrStdout(), string(errResp))
					continue
				}
				if len(resp) == 0 {
					continue
				}
				fmt.Fprintln(c.OutOrStdout(), string(resp))
			}
			return sc.Err()
		},
	}
	mcpServeCmd.Flags().BoolVar(&mcpStdio, "stdio", true, "Serve MCP over stdio (JSON-RPC 2.0)")
	mcpServeCmd.Flags().StringVar(&mcpBay, "bay", "", "Optional bay ID to scope the MCP session (S3)")
	mcpCmd.AddCommand(
		&cobra.Command{
			Use:   "tools",
			Short: "List MCP tools exposed (capped at operator role)",
			RunE: func(c *cobra.Command, _ []string) error {
				b, _ := json.MarshalIndent(map[string]any{"max_role": mcpSrv.MaxAllowedRole(), "tools": mcpSrv.Tools()}, "", "  ")
				fmt.Fprintln(c.OutOrStdout(), string(b))
				return nil
			},
		},
		mcpServeCmd,
	)

	// 8. faktri secret set/has/delete (K12)
	var secretPrefix string
	var secretFromStdin bool
	var secretValue string
	secretCmd := &cobra.Command{Use: "secret", Short: "Manage OS-protected stage and integration secrets in the keystore (K11, K12)"}
	secretKey := func(name string) string {
		if secretPrefix == "" {
			if strings.Contains(name, ".") {
				return name
			}
			return "secret." + name
		}
		if secretPrefix == "raw" {
			return name
		}
		return secretPrefix + "." + name
	}
	secretSetCmd := &cobra.Command{
		Use:   "set <name>",
		Short: "Store a secret value in the OS keystore (reads stdin if --stdin or no --value)",
		Args:  cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			val := secretValue
			if secretFromStdin || val == "" {
				b, err := io.ReadAll(c.InOrStdin())
				if err != nil {
					return err
				}
				val = strings.TrimRight(string(b), "\r\n")
			}
			if val == "" {
				return exitcode.Wrap(exitcode.Manifest, fmt.Errorf("secret value cannot be empty (pass --value or --stdin)"))
			}
			k := secretKey(args[0])
			if err := ks.Set(k, []byte(val)); err != nil {
				return err
			}
			fmt.Fprintf(c.OutOrStdout(), "Stored secret %s\n", k)
			return nil
		},
	}
	secretSetCmd.Flags().StringVar(&secretPrefix, "prefix", "secret", "Keystore prefix (secret, landing, tracker, channel, llm, or raw)")
	secretSetCmd.Flags().StringVar(&secretValue, "value", "", "Secret value (prefer --stdin to avoid shell history)")
	secretSetCmd.Flags().BoolVar(&secretFromStdin, "stdin", false, "Read secret value from stdin")

	secretHasCmd := &cobra.Command{
		Use:   "has <name>",
		Short: "Check whether a secret exists in the keystore",
		Args:  cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			k := secretKey(args[0])
			present := ks.Has(k)
			fmt.Fprintf(c.OutOrStdout(), "%s: %v\n", k, present)
			if !present {
				return exitcode.Wrap(exitcode.Auth, fmt.Errorf("secret %s not found", k))
			}
			return nil
		},
	}
	secretHasCmd.Flags().StringVar(&secretPrefix, "prefix", "secret", "Keystore prefix")

	secretDelCmd := &cobra.Command{
		Use:   "delete <name>",
		Short: "Delete a secret from the keystore",
		Args:  cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			k := secretKey(args[0])
			if err := ks.Delete(k); err != nil {
				return err
			}
			fmt.Fprintf(c.OutOrStdout(), "Deleted secret %s\n", k)
			return nil
		},
	}
	secretDelCmd.Flags().StringVar(&secretPrefix, "prefix", "secret", "Keystore prefix")
	secretCmd.AddCommand(secretSetCmd, secretHasCmd, secretDelCmd)

	ctx.Effect(reg.RegisterCommand(withdrawCmd))
	ctx.Effect(reg.RegisterCommand(rolloutCmd))
	ctx.Effect(reg.RegisterCommand(promoteCmd))
	ctx.Effect(reg.RegisterCommand(doctorCmd))
	ctx.Effect(reg.RegisterCommand(backupCmd))
	ctx.Effect(reg.RegisterCommand(dataCmd))
	ctx.Effect(reg.RegisterCommand(mcpCmd))
	ctx.Effect(reg.RegisterCommand(secretCmd))
	return nil
}
