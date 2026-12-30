// Package managerfactory implements manager.bus (Factory Manager) and default manager.llm (B4, B5, N6).
package managerfactory

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	auditseam "github.com/pvkarthikk/FaktriOS/internal/seams/audit"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	evseam "github.com/pvkarthikk/FaktriOS/internal/seams/evolve"
	hoseam "github.com/pvkarthikk/FaktriOS/internal/seams/handoff"
	ipcseam "github.com/pvkarthikk/FaktriOS/internal/seams/ipc"
	ksseam "github.com/pvkarthikk/FaktriOS/internal/seams/keystore"
	mgrseam "github.com/pvkarthikk/FaktriOS/internal/seams/manager"
	policyseam "github.com/pvkarthikk/FaktriOS/internal/seams/policy"
	storeseam "github.com/pvkarthikk/FaktriOS/internal/seams/store"
)

// Plugin provides manager.bus and real HTTP manager.llm (K5).
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "manager/factory" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(storeseam.ServiceKey),
		cordis.Require(authseam.ServiceKey),
		cordis.Require(policyseam.ServiceKey),
		cordis.Require(auditseam.ServiceKey),
		cordis.Optional(ksseam.ServiceKey),
		cordis.Optional(ipcseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	st, _ := cordis.MustUse[storeseam.Store](ctx, storeseam.ServiceKey)
	au, _ := cordis.MustUse[authseam.Service](ctx, authseam.ServiceKey)
	pol, _ := cordis.MustUse[policyseam.Service](ctx, policyseam.ServiceKey)
	aud, _ := cordis.MustUse[auditseam.Service](ctx, auditseam.ServiceKey)
	ks, _ := cordis.Use[ksseam.Store](ctx, ksseam.ServiceKey)

	if _, ok := cordis.Use[mgrseam.LLM](ctx, mgrseam.LLMKey); !ok {
		_, _ = ctx.Provide(mgrseam.LLMKey, &httpLLM{ks: ks, policy: pol})
	}
	b := &bus{ctx: ctx, store: st, auth: au, policy: pol, audit: aud}
	if _, err := ctx.Provide(mgrseam.BusKey, b); err != nil {
		return err
	}
	if srv, ok := cordis.Use[ipcseam.Server](ctx, ipcseam.ServiceKey); ok {
		ctx.Effect(srv.RegisterRoute("POST /api/v1/chat", ipcseam.RoutePolicy{MinRole: authseam.RoleViewer}, func(w http.ResponseWriter, r *http.Request) {
			var req mgrseam.ChatRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, "invalid json", http.StatusBadRequest)
				return
			}
			resp, err := b.SendChat(req)
			if err != nil {
				http.Error(w, err.Error(), http.StatusForbidden)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(resp)
		}))
	}
	return nil
}

type bus struct {
	ctx    *cordis.Context
	store  storeseam.Store
	auth   authseam.Service
	policy policyseam.Service
	audit  auditseam.Service
}

func newID(prefix string) string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return prefix + "_" + hex.EncodeToString(b[:])
}

func (b *bus) ensureThread(threadID, bayID, autonomy string, forceNew bool) (string, error) {
	db, err := b.store.DB()
	if err != nil {
		return "", err
	}
	if autonomy == "" {
		autonomy = "supervised"
	}
	scope := "factory"
	if bayID != "" {
		scope = "bay"
	}
	if threadID != "" && !forceNew {
		var existing string
		if err := db.QueryRow(`SELECT id FROM chat_threads WHERE id = ?`, threadID).Scan(&existing); err == nil {
			return existing, nil
		}
	}
	if threadID == "" || forceNew {
		threadID = newID("thr")
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, err = db.Exec(`INSERT OR IGNORE INTO chat_threads (id, scope, bay_id, autonomy, tainted, taint_reason, created_at, updated_at)
		VALUES (?, ?, ?, ?, 0, '', ?, ?)`, threadID, scope, bayID, autonomy, now, now)
	return threadID, err
}

func (b *bus) SendChat(req mgrseam.ChatRequest) (mgrseam.ChatResponse, error) {
	db, err := b.store.DB()
	if err != nil {
		return mgrseam.ChatResponse{}, err
	}
	_ = b.auth.EnsureServicePrincipal("svc_manager:factory")
	if req.BayID != "" {
		_ = b.auth.EnsureServicePrincipal("svc_manager:" + req.BayID)
	}

	threadID, err := b.ensureThread(req.ThreadID, req.BayID, req.Autonomy, req.NewThread)
	if err != nil {
		return mgrseam.ChatResponse{}, err
	}
	if req.ClearTaint {
		if err := b.ClearTaint(threadID, req.UserID); err != nil {
			return mgrseam.ChatResponse{}, err
		}
	}

	now := time.Now().UTC().Format(time.RFC3339)
	_, _ = db.Exec(`INSERT INTO chat_messages (id, thread_id, role, sender, content, tainted, created_at) VALUES (?, ?, 'user', ?, ?, 0, ?)`,
		newID("msg"), threadID, req.UserID, req.Message, now)

	managerID := "svc_manager:factory"
	reply := ""

	// P1.20: Handle explicit /assign <bay-id> <task> directive through ExecuteTool (enforcing R9 taint lock & S3).
	if strings.HasPrefix(strings.TrimSpace(req.Message), "/assign ") {
		parts := strings.SplitN(strings.TrimSpace(req.Message), " ", 3)
		if len(parts) < 2 || strings.TrimSpace(parts[1]) == "" {
			return mgrseam.ChatResponse{}, fmt.Errorf("usage: /assign <bay-id> [task description]")
		}
		targetBay := strings.TrimSpace(parts[1])
		taskDesc := ""
		if len(parts) == 3 {
			taskDesc = strings.TrimSpace(parts[2])
		}
		tc := &mgrseam.ToolCallPayload{
			ThreadID: threadID,
			ActorID:  req.UserID,
			Autonomy: req.Autonomy,
			ToolName: "assign_task",
			Mutating: true,
			Args: map[string]any{
				"bay_id": targetBay,
				"task":   taskDesc,
			},
		}
		if err := b.ExecuteTool(tc); err != nil {
			return mgrseam.ChatResponse{}, err
		}
		reply = fmt.Sprintf("Assigned task on %s: %v", targetBay, tc.Result)
		managerID = "svc_manager:" + targetBay
	} else if req.BayID != "" {
		managerID = "svc_manager:" + req.BayID
		m := &mgrseam.ManagerMsg{
			MsgVersion: "faktri.msg/v1",
			ID:         newID("fmsg"),
			ThreadID:   threadID,
			From:       "svc_manager:factory",
			To:         managerID,
			BayID:      req.BayID,
			Text:       req.Message,
			CreatedAt:  now,
		}
		if err := b.ctx.DispatchSerial(mgrseam.EventMsg, m); err != nil {
			return mgrseam.ChatResponse{}, err
		}
		reply = m.Reply
		if reply == "" {
			if llm, ok := cordis.Use[mgrseam.LLM](b.ctx, mgrseam.LLMKey); ok {
				var llmErr error
				reply, llmErr = llm.Complete("Bay Manager "+req.BayID, req.Message, map[string]any{"scope": "bay:" + req.BayID})
				if llmErr != nil {
					return mgrseam.ChatResponse{}, llmErr
				}
			}
		}
		m.Reply = reply
		mBytes, _ := json.Marshal(m)
		_, _ = db.Exec(`INSERT INTO manager_transcripts (id, thread_id, from_actor, to_actor, bay_id, msg_json, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			m.ID, threadID, m.From, m.To, req.BayID, string(mBytes), now)
		_, _ = b.audit.Append(managerID, "service", "manager_msg_exchange", req.BayID, map[string]any{"thread_id": threadID, "msg_id": m.ID})
	} else {
		bays, _ := b.policy.ListBays()
		if llm, ok := cordis.Use[mgrseam.LLM](b.ctx, mgrseam.LLMKey); ok {
			var llmErr error
			reply, llmErr = llm.Complete("Factory Manager", req.Message, map[string]any{"scope": "factory", "bay_count": len(bays)})
			if llmErr != nil {
				return mgrseam.ChatResponse{}, llmErr
			}
		}
		m := mgrseam.ManagerMsg{
			MsgVersion: "faktri.msg/v1",
			ID:         newID("fmsg"),
			ThreadID:   threadID,
			From:       req.UserID,
			To:         "svc_manager:factory",
			Text:       req.Message,
			Reply:      reply,
			CreatedAt:  now,
		}
		mBytes, _ := json.Marshal(m)
		_, _ = db.Exec(`INSERT INTO manager_transcripts (id, thread_id, from_actor, to_actor, bay_id, msg_json, created_at) VALUES (?, ?, ?, ?, '', ?, ?)`,
			m.ID, threadID, m.From, m.To, string(mBytes), now)
	}

	_, _ = db.Exec(`INSERT INTO chat_messages (id, thread_id, role, sender, content, tainted, created_at) VALUES (?, ?, 'assistant', ?, ?, 0, ?)`,
		newID("msg"), threadID, managerID, reply, now)

	tainted, reason, _ := b.IsTainted(threadID)
	tr, _ := b.Transcripts(threadID)
	return mgrseam.ChatResponse{
		ThreadID:    threadID,
		ManagerID:   managerID,
		Reply:       reply,
		Tainted:     tainted,
		TaintReason: reason,
		Transcript:  tr,
	}, nil
}

func (b *bus) ExecuteTool(tc *mgrseam.ToolCallPayload) error {
	if tc.ActorID == "" {
		tc.ActorID = "svc_manager:factory"
	}
	if tc.ThreadID != "" {
		_, _ = b.ensureThread(tc.ThreadID, "", tc.Autonomy, false)
	}
	_, err := b.ctx.DispatchWaterfall(mgrseam.EventToolCall, tc, func(p any) (any, error) {
		cur := p.(*mgrseam.ToolCallPayload)
		switch cur.ToolName {
		case "assign_task", "trigger_run", "run_bay":
			eng, ok := cordis.Use[engseam.Scheduler](b.ctx, engseam.ServiceKey)
			if !ok {
				return nil, fmt.Errorf("engine.scheduler unavailable for %s", cur.ToolName)
			}
			bayID, _ := cur.Args["bay_id"].(string)
			if strings.TrimSpace(bayID) == "" {
				return nil, fmt.Errorf("%s requires args.bay_id", cur.ToolName)
			}
			mode, _ := cur.Args["mode"].(string)
			if mode == "" {
				mode = "queue"
			}
			inputs := map[string]any{"source": "manager", "tool": cur.ToolName}
			if task, ok := cur.Args["task"].(string); ok && task != "" {
				inputs["task"] = task
			}
			run, err := eng.Enqueue(engseam.EnqueueRequest{
				BayID:       bayID,
				Mode:        mode,
				TriggerType: "manager",
				InitiatorID: cur.ActorID,
				Inputs:      inputs,
			})
			if err != nil {
				return nil, err
			}
			cur.Result = map[string]any{"run_id": run.ID, "bay_id": run.BayID, "status": run.Status}
			_, _ = b.audit.Append(cur.ActorID, "service", "manager_task_assigned", run.ID, map[string]any{"bay_id": bayID, "tool": cur.ToolName})
			return cur, nil
		case "list_bays":
			bays, err := b.policy.ListBays()
			if err != nil {
				return nil, err
			}
			cur.Result = map[string]any{"bays": bays}
			return cur, nil
		case "bay_status":
			eng, ok := cordis.Use[engseam.Scheduler](b.ctx, engseam.ServiceKey)
			if !ok {
				return nil, fmt.Errorf("engine.scheduler unavailable for bay_status")
			}
			bayID, _ := cur.Args["bay_id"].(string)
			runs, err := eng.ListRuns(bayID, 5)
			if err != nil {
				return nil, err
			}
			cur.Result = map[string]any{"runs": runs}
			return cur, nil
		case "read_logs":
			runID, _ := cur.Args["run_id"].(string)
			stageID, _ := cur.Args["stage_id"].(string)
			logs := ""
			if eng, ok := cordis.Use[engseam.Scheduler](b.ctx, engseam.ServiceKey); ok && runID != "" {
				logs, _ = eng.Logs(runID, stageID)
			}
			cur.Result = map[string]any{"run_id": runID, "stage_id": stageID, "logs": logs}
			return cur, nil
		case "read_handoff":
			hid, _ := cur.Args["handoff_id"].(string)
			var env any
			if hb, ok := cordis.Use[hoseam.Bus](b.ctx, hoseam.ServiceKey); ok && hid != "" {
				env, _ = hb.Get(hid)
			}
			cur.Result = map[string]any{"handoff_id": hid, "envelope": env}
			return cur, nil
		case "propose_evolve":
			ev, ok := cordis.Use[evseam.Engine](b.ctx, evseam.ServiceKey)
			if !ok {
				return nil, fmt.Errorf("evolve.engine unavailable for propose_evolve")
			}
			var epIDs []string
			if rawIDs, ok := cur.Args["episode_ids"].([]string); ok {
				epIDs = rawIDs
			} else if rawAny, ok := cur.Args["episode_ids"].([]any); ok {
				for _, x := range rawAny {
					if s, ok := x.(string); ok {
						epIDs = append(epIDs, s)
					}
				}
			}
			var impact *float64
			if f, ok := cur.Args["projected_impact_pct"].(float64); ok {
				impact = &f
			}
			strArg := func(k string) string {
				v, _ := cur.Args[k].(string)
				return v
			}
			prop, err := ev.Propose(evseam.ProposeRequest{
				Scope:              strArg("scope"),
				BayID:              strArg("bay_id"),
				ProposedBy:         strArg("proposed_by"),
				Category:           strArg("category"),
				Title:              strArg("title"),
				Summary:            strArg("summary"),
				TargetKind:         strArg("target_kind"),
				TargetPath:         strArg("target_path"),
				Patch:              strArg("patch"),
				EpisodeIDs:         epIDs,
				ProjectedImpactPct: impact,
			})
			if err != nil {
				return nil, err
			}
			if prop.Status == evseam.StatusObserving {
				cur.Result = map[string]any{
					"status":          evseam.StatusObserving,
					"notified":        false,
					"observe_reasons": prop.ObserveReasons,
					"proposal":        prop,
				}
				return cur, nil
			}
			_, _ = b.audit.Append(cur.ActorID, "service", "manager_evolution_proposed", prop.ID, map[string]any{"bay_id": prop.BayID, "confidence": prop.Confidence})
			cur.Result = map[string]any{
				"status":      prop.Status,
				"notified":    true,
				"proposal_id": prop.ID,
				"proposal":    prop,
			}
			return cur, nil
		case "read_pr", "read_issue", "read_remote_msg":
			cur.Result = map[string]any{"tool": cur.ToolName, "args": cur.Args}
			return cur, nil
		default:
			if cur.Result == nil {
				return nil, fmt.Errorf("unknown manager tool %q", cur.ToolName)
			}
			return cur, nil
		}
	})
	return err
}

func (b *bus) ClearTaint(threadID, actorID string) error {
	db, err := b.store.DB()
	if err != nil {
		return err
	}
	_, err = db.Exec(`UPDATE chat_threads SET tainted = 0, taint_reason = '', updated_at = ? WHERE id = ?`,
		time.Now().UTC().Format(time.RFC3339), threadID)
	if err == nil {
		_, _ = b.audit.Append(actorID, "operator", "manager_taint_cleared", threadID, nil)
	}
	return err
}

func (b *bus) MarkTainted(threadID, reason string) error {
	db, err := b.store.DB()
	if err != nil {
		return err
	}
	_, err = db.Exec(`UPDATE chat_threads SET tainted = 1, taint_reason = ?, updated_at = ? WHERE id = ?`,
		reason, time.Now().UTC().Format(time.RFC3339), threadID)
	return err
}

func (b *bus) IsTainted(threadID string) (bool, string, error) {
	db, err := b.store.DB()
	if err != nil {
		return false, "", err
	}
	var t int
	var reason string
	err = db.QueryRow(`SELECT tainted, taint_reason FROM chat_threads WHERE id = ?`, threadID).Scan(&t, &reason)
	if err == sql.ErrNoRows {
		return false, "", nil
	}
	return t == 1, reason, err
}

func (b *bus) Transcripts(threadID string) ([]mgrseam.ManagerMsg, error) {
	db, err := b.store.DB()
	if err != nil {
		return nil, err
	}
	rows, err := db.Query(`SELECT msg_json FROM manager_transcripts WHERE thread_id = ? ORDER BY rowid ASC`, threadID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []mgrseam.ManagerMsg
	for rows.Next() {
		var raw string
		if rows.Scan(&raw) == nil {
			var m mgrseam.ManagerMsg
			if json.Unmarshal([]byte(raw), &m) == nil {
				out = append(out, m)
			}
		}
	}
	return out, rows.Err()
}
