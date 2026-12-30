// Package managertaint implements the Sealed manager/taint Cordis plugin (N6, N10, R9).
// It attaches with Prepend: true on manager/tool-call so no downstream plugin can bypass
// untrusted tool_data wrapping or persistent thread taint locks.
package managertaint

import (
	"fmt"
	"strings"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	auditseam "github.com/pvkarthikk/FaktriOS/internal/seams/audit"
	mgrseam "github.com/pvkarthikk/FaktriOS/internal/seams/manager"
	storeseam "github.com/pvkarthikk/FaktriOS/internal/seams/store"
)

// Plugin is Sealed and prepends the taint & privilege guard onto manager/tool-call.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "manager/taint" }
func (plugin) Sealed() bool { return true }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(storeseam.ServiceKey),
		cordis.Require(auditseam.ServiceKey),
	}
}

var (
	// N6: Capabilities unconditionally forbidden to svc_manager:* principals.
	forbiddenManagerTools = map[string]bool{
		"approve":       true,
		"approve_run":   true,
		"policy_edit":   true,
		"policy_approve": true,
		"shell_exec":    true,
		"fs_read":       true,
		"fs_write":      true,
	}
	// N10/R9: Untrusted read tools that persistently taint the conversation thread.
	untrustedReadTools = map[string]bool{
		"read_handoff":    true,
		"read_logs":       true,
		"read_pr":         true,
		"read_issue":      true,
		"read_remote_msg": true,
	}
	// Mutating tools blocked whenever a thread is tainted (even in autonomous mode, R9).
	mutatingTools = map[string]bool{
		"assign_task":    true,
		"run_bay":        true,
		"trigger_run":    true,
		"emit_handoff":   true,
		"edit_manifest":  true,
		"pause_bay":      true,
		"propose_evolve": true,
	}
)

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	st, _ := cordis.MustUse[storeseam.Store](ctx, storeseam.ServiceKey)
	aud, _ := cordis.MustUse[auditseam.Service](ctx, auditseam.ServiceKey)

	_, err := ctx.Waterfall(mgrseam.EventToolCall, func(_ *cordis.Context, payload any, next cordis.WaterfallNext) (any, error) {
		tc := payload.(*mgrseam.ToolCallPayload)

		// N6: Manager service identities NEVER get approvals, policy edits, shell, or FS access.
		if strings.HasPrefix(tc.ActorID, "svc_manager:") && forbiddenManagerTools[tc.ToolName] {
			tc.Blocked = true
			tc.BlockReason = fmt.Sprintf("N6: manager identity %q is forbidden from calling %q", tc.ActorID, tc.ToolName)
			_, _ = aud.Append(tc.ActorID, "service", "manager_tool_denied_n6", tc.ToolName, map[string]any{"thread_id": tc.ThreadID})
			return tc, exitcode.Wrap(exitcode.Auth, fmt.Errorf("%s", tc.BlockReason))
		}

		// R9: Check persistent chat_threads.tainted flag BEFORE allowing any mutating tool!
		isMut := tc.Mutating || mutatingTools[tc.ToolName]
		if isMut && tc.ThreadID != "" {
			if tainted, reason := isThreadTainted(st, tc.ThreadID); tainted {
				tc.Blocked = true
				tc.BlockReason = fmt.Sprintf("R9: thread %s is tainted (%s); mutating tool %q blocked across turns until --new or --clear-taint", tc.ThreadID, reason, tc.ToolName)
				_, _ = aud.Append(tc.ActorID, "service", "manager_taint_block", tc.ToolName, map[string]any{"thread_id": tc.ThreadID, "reason": reason})
				return tc, exitcode.Wrap(exitcode.Auth, fmt.Errorf("%s", tc.BlockReason))
			}
		}

		// Execute downstream tool handler.
		out, err := next(tc)
		if err != nil {
			return out, err
		}

		// N10 & R9: If tool read untrusted external/payload/log/PR text, wrap as role:"tool_data" and persist tainted=1!
		if tc.UntrustedSrc || untrustedReadTools[tc.ToolName] {
			tc.ResultRole = "tool_data"
			if tc.ThreadID != "" {
				markThreadTainted(st, tc.ThreadID, "read untrusted "+tc.ToolName)
				_, _ = aud.Append(tc.ActorID, "service", "manager_thread_tainted", tc.ThreadID, map[string]any{"tool": tc.ToolName})
			}
		}
		return tc, nil
	}, cordis.ListenerOptions{Prepend: true})
	return err
}

func isThreadTainted(st storeseam.Store, threadID string) (bool, string) {
	db, err := st.DB()
	if err != nil {
		return false, ""
	}
	var t int
	var reason string
	if err := db.QueryRow(`SELECT tainted, taint_reason FROM chat_threads WHERE id = ?`, threadID).Scan(&t, &reason); err == nil {
		return t == 1, reason
	}
	return false, ""
}

func markThreadTainted(st storeseam.Store, threadID, reason string) {
	if db, err := st.DB(); err == nil {
		_, _ = db.Exec(`UPDATE chat_threads SET tainted = 1, taint_reason = ?, updated_at = ? WHERE id = ?`,
			reason, time.Now().UTC().Format(time.RFC3339), threadID)
	}
}
