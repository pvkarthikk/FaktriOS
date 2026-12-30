// Package cmdfull registers Phase 8 CLI subcommands: ui, changeset, template, memory, evolve.
package cmdfull

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	csseam "github.com/pvkarthikk/FaktriOS/internal/seams/changeset"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	evseam "github.com/pvkarthikk/FaktriOS/internal/seams/evolve"
	memseam "github.com/pvkarthikk/FaktriOS/internal/seams/memory"
	tplseam "github.com/pvkarthikk/FaktriOS/internal/seams/template"
	uiseam "github.com/pvkarthikk/FaktriOS/internal/seams/webui"
	"github.com/spf13/cobra"
)

// Plugin registers ui, changeset, template, memory, and evolve subcommands.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "cli/cmd-full" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(cliseam.ServiceKey),
		cordis.Require(uiseam.ServiceKey),
		cordis.Require(csseam.ServiceKey),
		cordis.Require(tplseam.ServiceKey),
		cordis.Require(memseam.ServiceKey),
		cordis.Require(evseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	reg, _ := cordis.MustUse[cliseam.Registry](ctx, cliseam.ServiceKey)
	ui, _ := cordis.MustUse[uiseam.Host](ctx, uiseam.ServiceKey)
	cs, _ := cordis.MustUse[csseam.Coordinator](ctx, csseam.ServiceKey)
	tpl, _ := cordis.MustUse[tplseam.Catalog](ctx, tplseam.ServiceKey)
	mem, _ := cordis.MustUse[memseam.Store](ctx, memseam.ServiceKey)
	ev, _ := cordis.MustUse[evseam.Engine](ctx, evseam.ServiceKey)

	// --- faktri ui ---
	var listen, tlsCert, tlsKey string
	var noOpen, checkOnly bool
	uiCmd := &cobra.Command{
		Use:   "ui",
		Short: "Serve the embedded React Web UI with S18 security controls",
		RunE: func(cmd *cobra.Command, _ []string) error {
			_ = noOpen
			srv, url, err := ui.Serve(uiseam.ServeOptions{
				ListenAddr:  listen,
				TLSCertPath: tlsCert,
				TLSKeyPath:  tlsKey,
			})
			if err != nil {
				return err
			}
			if checkOnly {
				defer srv.Close()
			}
			return json.NewEncoder(cmd.OutOrStdout()).Encode(map[string]any{
				"url":    url,
				"panels": len(ui.Panels()),
				"s18":    true,
			})
		},
	}
	uiCmd.Flags().StringVar(&listen, "listen", "127.0.0.1:4173", "address to bind")
	uiCmd.Flags().BoolVar(&noOpen, "no-open", false, "do not launch system browser")
	uiCmd.Flags().StringVar(&tlsCert, "tls-cert", "", "TLS 1.3 certificate path (required beyond loopback)")
	uiCmd.Flags().StringVar(&tlsKey, "tls-key", "", "TLS 1.3 key path (required beyond loopback)")
	uiCmd.Flags().BoolVar(&checkOnly, "check-only", false, "verify listener startup and exit cleanly")

	// --- faktri changeset ---
	csCmd := &cobra.Command{Use: "changeset", Short: "Manage linked cross-bay PR change sets (G6)"}
	csCmd.AddCommand(&cobra.Command{
		Use: "list",
		RunE: func(cmd *cobra.Command, _ []string) error {
			list, err := cs.List()
			if err != nil {
				return err
			}
			return json.NewEncoder(cmd.OutOrStdout()).Encode(list)
		},
	})
	var csTitle, csBays, csActor string
	csCreate := &cobra.Command{
		Use: "create",
		RunE: func(cmd *cobra.Command, _ []string) error {
			var bays []string
			for _, b := range strings.Split(csBays, ",") {
				if s := strings.TrimSpace(b); s != "" {
					bays = append(bays, s)
				}
			}
			res, err := cs.Create(csseam.CreateRequest{Title: csTitle, CreatedBy: csActor, Bays: bays})
			if err != nil {
				return err
			}
			return json.NewEncoder(cmd.OutOrStdout()).Encode(res)
		},
	}
	csCreate.Flags().StringVar(&csTitle, "title", "Linked change set", "change set title")
	csCreate.Flags().StringVar(&csBays, "bays", "", "comma-separated bay IDs")
	csCreate.Flags().StringVar(&csActor, "actor", "usr_operator", "actor ID")
	csCmd.AddCommand(csCreate)

	// --- faktri template ---
	tplCmd := &cobra.Command{Use: "template", Short: "Inspect curated bay templates and admin-pinned Git packs (F19)"}
	tplCmd.AddCommand(&cobra.Command{
		Use: "list",
		RunE: func(cmd *cobra.Command, _ []string) error {
			list, err := tpl.List()
			if err != nil {
				return err
			}
			return json.NewEncoder(cmd.OutOrStdout()).Encode(list)
		},
	})
	tplCmd.AddCommand(&cobra.Command{
		Use:  "show <id>",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			info, err := tpl.Show(args[0])
			if err != nil {
				return err
			}
			return json.NewEncoder(cmd.OutOrStdout()).Encode(info)
		},
	})
	var packID, packCommit, packSHA, packArchive, packActor string
	tplAdd := &cobra.Command{
		Use:  "add <git-url>",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var raw []byte
			if packArchive != "" {
				var err error
				raw, err = os.ReadFile(packArchive)
				if err != nil {
					return err
				}
			}
			p, err := tpl.AddPack(tplseam.AddPackRequest{
				ID:             packID,
				GitURL:         args[0],
				CommitSHA:      packCommit,
				ExpectedSHA256: packSHA,
				ArchiveBytes:   raw,
				ActorID:        packActor,
			})
			if err != nil {
				return err
			}
			return json.NewEncoder(cmd.OutOrStdout()).Encode(p)
		},
	}
	tplAdd.Flags().StringVar(&packID, "id", "", "pack ID")
	tplAdd.Flags().StringVar(&packCommit, "commit", "", "pinned commit SHA")
	tplAdd.Flags().StringVar(&packSHA, "sha256", "", "expected archive SHA-256")
	tplAdd.Flags().StringVar(&packArchive, "archive", "", "local archive file")
	tplAdd.Flags().StringVar(&packActor, "actor", "usr_operator", "actor ID")
	tplCmd.AddCommand(tplAdd)

	// --- faktri memory ---
	memCmd := &cobra.Command{Use: "memory", Short: "Inspect, pin, approve playbooks, and purge 3-tier bay memory (F20)"}
	var memBay, memTier, memActor string
	var memAll bool
	memQuery := &cobra.Command{
		Use: "query",
		RunE: func(cmd *cobra.Command, _ []string) error {
			res, err := mem.Query(memseam.QueryOptions{BayID: memBay, Tier: memTier, IncludeInactive: memAll})
			if err != nil {
				return err
			}
			return json.NewEncoder(cmd.OutOrStdout()).Encode(res)
		},
	}
	memQuery.Flags().StringVar(&memBay, "bay", "", "bay ID")
	memQuery.Flags().StringVar(&memTier, "tier", "", "tier")
	memQuery.Flags().BoolVar(&memAll, "include-inactive", false, "include inactive playbooks")
	memCmd.AddCommand(memQuery)

	memApprove := &cobra.Command{
		Use:  "approve-playbook <id>",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := mem.ApprovePlaybook(args[0], memActor)
			if err != nil {
				return err
			}
			return json.NewEncoder(cmd.OutOrStdout()).Encode(res)
		},
	}
	memApprove.Flags().StringVar(&memActor, "actor", "usr_approver", "actor ID")
	memCmd.AddCommand(memApprove)

	// --- faktri evolve ---
	evCmd := &cobra.Command{Use: "evolve", Short: "Governed, daemon-graded self-evolution proposals and trials (F20)"}
	evCmd.AddCommand(&cobra.Command{
		Use: "status",
		RunE: func(cmd *cobra.Command, _ []string) error {
			en, capN := ev.Config()
			return json.NewEncoder(cmd.OutOrStdout()).Encode(map[string]any{"enabled": en, "max_open_factory": capN})
		},
	})
	evCmd.AddCommand(&cobra.Command{
		Use: "list",
		RunE: func(cmd *cobra.Command, _ []string) error {
			list, err := ev.List("")
			if err != nil {
				return err
			}
			return json.NewEncoder(cmd.OutOrStdout()).Encode(list)
		},
	})
	var evCap int
	var evActor string
	evEnable := &cobra.Command{
		Use: "enable",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := ev.Enable(true, evCap, evActor); err != nil {
				return err
			}
			return json.NewEncoder(cmd.OutOrStdout()).Encode(map[string]any{"enabled": true, "max_open_factory": evCap})
		},
	}
	evEnable.Flags().IntVar(&evCap, "max-open", 10, "factory-wide open proposal cap")
	evEnable.Flags().StringVar(&evActor, "actor", "usr_admin", "admin actor ID")
	evCmd.AddCommand(evEnable)

	disposers := []cordis.Disposer{
		reg.RegisterCommand(uiCmd),
		reg.RegisterCommand(csCmd),
		reg.RegisterCommand(tplCmd),
		reg.RegisterCommand(memCmd),
		reg.RegisterCommand(evCmd),
	}
	ctx.Effect(func() {
		for i := len(disposers) - 1; i >= 0; i-- {
			disposers[i]()
		}
	})
	_ = fmt.Sprintf
	return nil
}
