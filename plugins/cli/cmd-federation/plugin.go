// Package cmdfederation registers Phase 7 CLI commands: keys, remote, attest, and audit-anchor.
package cmdfederation

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	attseam "github.com/pvkarthikk/FaktriOS/internal/seams/attest"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	fedseam "github.com/pvkarthikk/FaktriOS/internal/seams/federation"
	ksseam "github.com/pvkarthikk/FaktriOS/internal/seams/keystore"
	auditanchor "github.com/pvkarthikk/FaktriOS/plugins/audit/anchor"
	"github.com/spf13/cobra"
)

const cliSessionSlot = "cli.session.token"

var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "cli/cmd-federation" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(cliseam.ServiceKey),
		cordis.Require(authseam.ServiceKey),
		cordis.Require(ksseam.ServiceKey),
		cordis.Require(fedseam.KeysKey),
		cordis.Require(fedseam.TransportKey),
		cordis.Require(attseam.ServiceKey),
		cordis.Require(auditanchor.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	reg, _ := cordis.MustUse[cliseam.Registry](ctx, cliseam.ServiceKey)
	authSvc, _ := cordis.MustUse[authseam.Service](ctx, authseam.ServiceKey)
	ks, _ := cordis.MustUse[ksseam.Store](ctx, ksseam.ServiceKey)
	km, _ := cordis.MustUse[fedseam.KeyManager](ctx, fedseam.KeysKey)
	tr, _ := cordis.MustUse[fedseam.Transport](ctx, fedseam.TransportKey)
	att, _ := cordis.MustUse[attseam.Exporter](ctx, attseam.ServiceKey)
	anc, _ := cordis.MustUse[auditanchor.Service](ctx, auditanchor.ServiceKey)

	currentActor := func() (string, error) {
		raw, err := ks.Get(cliSessionSlot)
		if err != nil || len(raw) == 0 {
			return "", exitcode.Wrap(exitcode.Auth, fmt.Errorf("not logged in; run 'faktri login'"))
		}
		sess, err := authSvc.VerifyToken(string(raw))
		if err != nil {
			return "", err
		}
		return sess.PrincipalID, nil
	}

	// 1. faktri keys list | rotate | revoke (S6)
	keysCmd := &cobra.Command{Use: "keys", Short: "Manage factory Ed25519 signing keys (S6)"}
	keysCmd.AddCommand(
		&cobra.Command{
			Use:   "list",
			Short: "List active, retiring, and revoked Ed25519 keys",
			RunE: func(c *cobra.Command, _ []string) error {
				_, _, _ = km.ActiveKey()
				list, err := km.List()
				if err != nil {
					return err
				}
				b, _ := json.MarshalIndent(list, "", "  ")
				fmt.Fprintln(c.OutOrStdout(), string(b))
				return nil
			},
		},
		&cobra.Command{
			Use:   "rotate",
			Short: "Rotate active Ed25519 signing key with grace window",
			RunE: func(c *cobra.Command, _ []string) error {
				actor, err := currentActor()
				if err != nil {
					return err
				}
				rec, err := km.Rotate(actor)
				if err != nil {
					return err
				}
				fmt.Fprintf(c.OutOrStdout(), "Rotated signing key -> active=%s\n", rec.KeyID)
				return nil
			},
		},
		&cobra.Command{
			Use:   "revoke <key-id>",
			Short: "Immediately revoke a signing key (S6)",
			Args:  cobra.ExactArgs(1),
			RunE: func(c *cobra.Command, args []string) error {
				actor, err := currentActor()
				if err != nil {
					return err
				}
				if err := km.Revoke(args[0], actor); err != nil {
					return err
				}
				fmt.Fprintf(c.OutOrStdout(), "Revoked key %s\n", args[0])
				return nil
			},
		},
	)

	// 2. faktri remote init | list | approve | revoke (B12, F16)
	remoteCmd := &cobra.Command{Use: "remote", Short: "Manage paired federated remote factories (B12, F16)"}
	var invScopes []string
	initInvCmd := &cobra.Command{
		Use:   "init",
		Short: "Generate a single-use pairing invite for this factory",
		RunE: func(c *cobra.Command, _ []string) error {
			inv, err := tr.CreateInvite(invScopes)
			if err != nil {
				return err
			}
			b, _ := json.MarshalIndent(inv, "", "  ")
			fmt.Fprintln(c.OutOrStdout(), string(b))
			return nil
		},
	}
	initInvCmd.Flags().StringSliceVar(&invScopes, "scopes", nil, "Allowed scopes (readonly,handoff,receipt,chat,configure)")
	var addFile, addPeerID, addEndpoint, addPubKey, addKeyID, addProto string
	var addScopes []string
	addPeerCmd := &cobra.Command{
		Use:   "add",
		Short: "Register a remote federated factory peer from an invite JSON file or flags",
		RunE: func(c *cobra.Command, _ []string) error {
			var inv fedseam.Invite
			if addFile != "" {
				b, err := os.ReadFile(addFile)
				if err != nil {
					return err
				}
				if err := json.Unmarshal(b, &inv); err != nil {
					return err
				}
			}
			if addPeerID != "" {
				inv.FactoryID = addPeerID
			}
			if addEndpoint != "" {
				inv.Endpoint = addEndpoint
			}
			if addPubKey != "" {
				inv.PubKeyHex = addPubKey
			}
			if addKeyID != "" {
				inv.KeyID = addKeyID
			}
			if len(addScopes) > 0 {
				inv.Scopes = addScopes
			}
			if addProto != "" {
				inv.Protocol = addProto
			} else if inv.Protocol == "" {
				inv.Protocol = "faktri.fed/1"
			}
			p, err := tr.AddPeer(inv)
			if err != nil {
				return err
			}
			b, _ := json.MarshalIndent(p, "", "  ")
			fmt.Fprintln(c.OutOrStdout(), string(b))
			return nil
		},
	}
	addPeerCmd.Flags().StringVar(&addFile, "file", "", "Path to invite JSON file")
	addPeerCmd.Flags().StringVar(&addPeerID, "peer-id", "", "Remote factory peer ID")
	addPeerCmd.Flags().StringVar(&addEndpoint, "endpoint", "", "Remote factory TLS endpoint URL")
	addPeerCmd.Flags().StringVar(&addPubKey, "pubkey", "", "Remote Ed25519 public key hex")
	addPeerCmd.Flags().StringVar(&addKeyID, "key-id", "", "Remote key ID")
	addPeerCmd.Flags().StringSliceVar(&addScopes, "scopes", nil, "Allowed scopes")
	addPeerCmd.Flags().StringVar(&addProto, "protocol", "faktri.fed/1", "Protocol version")

	flushCmd := &cobra.Command{
		Use:   "flush [peer-id]",
		Short: "Flush pending offline federation outbox envelopes to one or all peers",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			var peerIDs []string
			if len(args) == 1 {
				peerIDs = []string{args[0]}
			} else {
				peers, err := tr.ListPeers()
				if err != nil {
					return err
				}
				for _, p := range peers {
					if p.Status != "revoked" {
						peerIDs = append(peerIDs, p.PeerID)
					}
				}
			}
			total := 0
			for _, pid := range peerIDs {
				n, _, err := tr.FlushOutbox(pid)
				if err != nil {
					fmt.Fprintf(c.OutOrStdout(), "peer %s: flush error: %v\n", pid, err)
					continue
				}
				total += n
				fmt.Fprintf(c.OutOrStdout(), "peer %s: flushed %d envelope(s)\n", pid, n)
			}
			fmt.Fprintf(c.OutOrStdout(), "Total flushed: %d\n", total)
			return nil
		},
	}

	remoteCmd.AddCommand(
		initInvCmd,
		addPeerCmd,
		flushCmd,
		&cobra.Command{
			Use:   "list",
			Short: "List paired remote factories",
			RunE: func(c *cobra.Command, _ []string) error {
				peers, err := tr.ListPeers()
				if err != nil {
					return err
				}
				b, _ := json.MarshalIndent(peers, "", "  ")
				fmt.Fprintln(c.OutOrStdout(), string(b))
				return nil
			},
		},
		&cobra.Command{
			Use:   "approve <peer-id>",
			Short: "Approve a pending remote factory peer",
			Args:  cobra.ExactArgs(1),
			RunE: func(c *cobra.Command, args []string) error {
				p, err := tr.ApprovePeer(args[0], nil)
				if err != nil {
					return err
				}
				fmt.Fprintf(c.OutOrStdout(), "Approved peer %s (status=%s)\n", p.PeerID, p.Status)
				return nil
			},
		},
		&cobra.Command{
			Use:   "revoke <peer-id>",
			Short: "Revoke a paired remote factory peer immediately (S6)",
			Args:  cobra.ExactArgs(1),
			RunE: func(c *cobra.Command, args []string) error {
				actor, err := currentActor()
				if err != nil {
					return err
				}
				if err := tr.RevokePeer(args[0], actor); err != nil {
					return err
				}
				fmt.Fprintf(c.OutOrStdout(), "Revoked peer %s\n", args[0])
				return nil
			},
		},
	)

	// 3. faktri attest export | verify (G9)
	attestCmd := &cobra.Command{Use: "attest", Short: "Export and verify in-toto/SLSA and CloudEvents provenance (G9)"}
	var attFormat, attOut string
	expCmd := &cobra.Command{
		Use:   "export <handoff-id>",
		Short: "Export a signed attestation for a handoff envelope",
		Args:  cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			doc, err := att.Export(attFormat, args[0])
			if err != nil {
				return err
			}
			if attOut != "" {
				if err := os.WriteFile(attOut, doc, 0o644); err != nil {
					return err
				}
				fmt.Fprintf(c.OutOrStdout(), "Exported %s attestation to %s\n", attFormat, attOut)
				return nil
			}
			fmt.Fprintln(c.OutOrStdout(), string(doc))
			return nil
		},
	}
	expCmd.Flags().StringVar(&attFormat, "format", "in-toto-slsa-v1", "Format: in-toto-slsa-v1 or cloudevents-1.0")
	expCmd.Flags().StringVarP(&attOut, "out", "o", "", "Output file path")

	var verFormat string
	verCmd := &cobra.Command{
		Use:   "verify <file>",
		Short: "Cryptographically verify an exported attestation file",
		Args:  cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			b, err := os.ReadFile(args[0])
			if err != nil {
				return err
			}
			ok, reason, err := att.Verify(verFormat, b)
			if err != nil || !ok {
				return exitcode.Wrap(exitcode.Contract, fmt.Errorf("attestation invalid: %s (%v)", reason, err))
			}
			fmt.Fprintf(c.OutOrStdout(), "ATTESTATION OK (%s): %s\n", verFormat, reason)
			return nil
		},
	}
	verCmd.Flags().StringVar(&verFormat, "format", "in-toto-slsa-v1", "Format: in-toto-slsa-v1 or cloudevents-1.0")
	attestCmd.AddCommand(expCmd, verCmd)

	// 4. faktri audit-anchor export | verify (R15)
	anchorCmd := &cobra.Command{Use: "audit-anchor", Short: "Export and verify external audit checkpoint anchors (R15)"}
	anchorCmd.AddCommand(
		&cobra.Command{
			Use:   "export <anchor-file>",
			Short: "Export an Ed25519-signed external audit checkpoint",
			Args:  cobra.ExactArgs(1),
			RunE: func(c *cobra.Command, args []string) error {
				a, err := anc.ExportAnchor(args[0])
				if err != nil {
					return err
				}
				fmt.Fprintf(c.OutOrStdout(), "Exported external anchor seq=%d to %s\n", a.Seq, args[0])
				return nil
			},
		},
		&cobra.Command{
			Use:   "verify <anchor-file>",
			Short: "Verify local audit log against an external anchor (catches rewritten chains, R15)",
			Args:  cobra.ExactArgs(1),
			RunE: func(c *cobra.Command, args []string) error {
				ok, reason, err := anc.VerifyAgainstAnchor(args[0])
				if err != nil || !ok {
					return exitcode.Wrap(exitcode.Runtime, fmt.Errorf("anchor verification failed: %s (%v)", reason, err))
				}
				fmt.Fprintf(c.OutOrStdout(), "ANCHOR OK: %s\n", reason)
				return nil
			},
		},
	)

	ctx.Effect(reg.RegisterCommand(keysCmd))
	ctx.Effect(reg.RegisterCommand(remoteCmd))
	ctx.Effect(reg.RegisterCommand(attestCmd))
	ctx.Effect(reg.RegisterCommand(anchorCmd))
	return nil
}
