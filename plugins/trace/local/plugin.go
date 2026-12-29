// Package tracelocal implements the trace.recorder Cordis plugin reconstructing cascade trees from root_run_id (G10).
package tracelocal

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	storeseam "github.com/pvkarthikk/FaktriOS/internal/seams/store"
	traceseam "github.com/pvkarthikk/FaktriOS/internal/seams/trace"
)

// Plugin provides trace.recorder reconstructing trigger -> run -> handoff -> dependent run -> receipt trees.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "trace/local" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{cordis.Require(storeseam.ServiceKey)}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	st, err := cordis.MustUse[storeseam.Store](ctx, storeseam.ServiceKey)
	if err != nil {
		return err
	}
	_, err = ctx.Provide(traceseam.ServiceKey, &recorder{store: st})
	return err
}

type recorder struct{ store storeseam.Store }

func (r *recorder) Tree(rootRunID string) (traceseam.CascadeTree, error) {
	db, err := r.store.DB()
	if err != nil {
		return traceseam.CascadeTree{}, err
	}
	sum := sha256.Sum256([]byte(rootRunID))
	tree := traceseam.CascadeTree{
		RootRunID: rootRunID,
		TraceID:   hex.EncodeToString(sum[:16]),
	}

	// Collect all runs under root_run_id.
	rows, err := db.Query(`SELECT id, bay_id, status, handoff_id, created_at FROM runs WHERE root_run_id = ? ORDER BY rowid ASC`, rootRunID)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var id, bay, st, hid, ts string
			if rows.Scan(&id, &bay, &st, &hid, &ts) == nil {
				tree.Nodes = append(tree.Nodes, traceseam.Node{
					Kind: "run", ID: id, BayID: bay, Status: st, ParentID: hid, Timestamp: ts,
				})
			}
		}
	}

	// Collect handoffs under root_run_id first (close cursor before querying receipts for SetMaxOpenConns(1)).
	var hNodes []traceseam.Node
	hRows, err := db.Query(`SELECT handoff_id, source_bay_id, event, source_run_id, emitted_at FROM handoff_envelopes WHERE root_run_id = ? ORDER BY rowid ASC`, rootRunID)
	if err == nil {
		for hRows.Next() {
			var hid, bay, ev, srcRun, ts string
			if hRows.Scan(&hid, &bay, &ev, &srcRun, &ts) == nil {
				hNodes = append(hNodes, traceseam.Node{
					Kind: "handoff", ID: hid, BayID: bay, Status: ev, ParentID: srcRun, Timestamp: ts,
				})
			}
		}
		_ = hRows.Close()
	}
	for i := range hNodes {
		rRows, err := db.Query(`SELECT receipt_id, responder_bay_id, outcome, completed_at FROM handoff_receipts WHERE handoff_id = ? ORDER BY rowid ASC`, hNodes[i].ID)
		if err == nil {
			for rRows.Next() {
				var rid, rbay, outcome, rts string
				if rRows.Scan(&rid, &rbay, &outcome, &rts) == nil {
					hNodes[i].Children = append(hNodes[i].Children, traceseam.Node{
						Kind: "receipt", ID: rid, BayID: rbay, Status: outcome, ParentID: hNodes[i].ID, Timestamp: rts,
					})
				}
			}
			_ = rRows.Close()
		}
		tree.Nodes = append(tree.Nodes, hNodes[i])
	}

	return tree, nil
}

func (r *recorder) FormatASCII(tree traceseam.CascadeTree) string {
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Trace %s (root_run=%s)\n", tree.TraceID, tree.RootRunID))
	for _, n := range tree.Nodes {
		sb.WriteString(fmt.Sprintf("├── [%s] %s bay=%s status=%s\n", n.Kind, n.ID, n.BayID, n.Status))
		for _, ch := range n.Children {
			sb.WriteString(fmt.Sprintf("│   └── [%s] %s bay=%s outcome=%s\n", ch.Kind, ch.ID, ch.BayID, ch.Status))
		}
	}
	return sb.String()
}
