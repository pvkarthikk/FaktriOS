// Package handofflocal implements the handoff.bus Cordis plugin: JCS hashing, Ed25519 signing,
// secret scanning (S11), schema validation, deps_sync (F3), when filtering (F4),
// migration_brief delivery (G5), N3 latest_handoffs guard, F5 pause queuing, and Q3 withdrawn check.
package handofflocal

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	"github.com/pvkarthikk/FaktriOS/internal/whenexpr"
	auditseam "github.com/pvkarthikk/FaktriOS/internal/seams/audit"
	chseam "github.com/pvkarthikk/FaktriOS/internal/seams/channel"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	hoseam "github.com/pvkarthikk/FaktriOS/internal/seams/handoff"
	ksseam "github.com/pvkarthikk/FaktriOS/internal/seams/keystore"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	pauseseam "github.com/pvkarthikk/FaktriOS/internal/seams/pause"
	policyseam "github.com/pvkarthikk/FaktriOS/internal/seams/policy"
	rcseam "github.com/pvkarthikk/FaktriOS/internal/seams/receipt"
	redactseam "github.com/pvkarthikk/FaktriOS/internal/seams/redact"
	schemaseam "github.com/pvkarthikk/FaktriOS/internal/seams/schema"
	storeseam "github.com/pvkarthikk/FaktriOS/internal/seams/store"
)

// Plugin provides handoff.bus and hooks run/pre-stage for Q3 withdrawn checks & G5 migration briefs.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "handoff/local" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(storeseam.ServiceKey),
		cordis.Require(schemaseam.ServiceKey),
		cordis.Require(ksseam.ServiceKey),
		cordis.Require(redactseam.ServiceKey),
		cordis.Require(policyseam.ServiceKey),
		cordis.Require(mseam.LoaderKey),
		cordis.Require(engseam.ServiceKey),
		cordis.Require(pauseseam.ServiceKey),
		cordis.Require(auditseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	st, _ := cordis.MustUse[storeseam.Store](ctx, storeseam.ServiceKey)
	sch, _ := cordis.MustUse[schemaseam.Registry](ctx, schemaseam.ServiceKey)
	ks, _ := cordis.MustUse[ksseam.Store](ctx, ksseam.ServiceKey)
	red, _ := cordis.MustUse[redactseam.Scrubber](ctx, redactseam.ServiceKey)
	pol, _ := cordis.MustUse[policyseam.Service](ctx, policyseam.ServiceKey)
	ldr, _ := cordis.MustUse[mseam.Loader](ctx, mseam.LoaderKey)
	eng, _ := cordis.MustUse[engseam.Scheduler](ctx, engseam.ServiceKey)
	ps, _ := cordis.MustUse[pauseseam.Controller](ctx, pauseseam.ServiceKey)
	aud, _ := cordis.MustUse[auditseam.Service](ctx, auditseam.ServiceKey)

	b := &bus{
		ctx:     ctx,
		store:   st,
		schemas: sch,
		ks:      ks,
		redact:  red,
		policy:  pol,
		loader:  ldr,
		engine:  eng,
		pause:   ps,
		audit:   aud,
	}
	if _, err := ctx.Provide(hoseam.ServiceKey, b); err != nil {
		return err
	}

	// Hook run/pre-stage: Q3 withdrawn handoff cancellation + G5 migration-brief.json writer.
	if _, err := ctx.Waterfall(engseam.EventPreStage, func(_ *cordis.Context, payload any, next cordis.WaterfallNext) (any, error) {
		p := payload.(*engseam.StageHookPayload)
		if p.Run != nil && p.Run.HandoffID != "" && b.IsWithdrawn(p.Run.HandoffID) {
			p.Cancel = true
			p.CancelCode = "handoff_withdrawn"
			return p, nil
		}
		if p.Run != nil && p.Workdir != "" && p.Run.Inputs != nil {
			if mb, ok := p.Run.Inputs["migration_brief"]; ok && mb != nil {
				dir := filepath.Join(p.Workdir, ".faktri", "run-context")
				_ = os.MkdirAll(dir, 0o755)
				mbPath := filepath.Join(dir, "migration-brief.json")
				if raw, err := json.MarshalIndent(mb, "", "  "); err == nil {
					_ = os.Chmod(mbPath, 0o644)
					_ = os.WriteFile(mbPath, raw, 0o444)
				}
			}
		}
		return next(p)
	}); err != nil {
		return err
	}

	// P0.1: Hook run/post-stage to automatically emit release/deploy handoff envelopes.
	_, err := ctx.Waterfall(engseam.EventPostStage, func(_ *cordis.Context, payload any, next cordis.WaterfallNext) (any, error) {
		p := payload.(*engseam.StageHookPayload)
		if !p.Simulate && p.ExitCode == 0 && p.Run != nil && p.Manifest != nil && (p.Stage.Role == "release" || p.Stage.Role == "deploy") {
			pl := p.Outputs
			if pl == nil {
				pl = map[string]any{}
			}
			emitReq := hoseam.EmitRequest{
				BayID:       p.Run.BayID,
				RunID:       p.Run.ID,
				RootRunID:   p.Run.RootRunID,
				Event:       p.Stage.Role,
				Payload:     pl,
				TriggerType: p.Run.TriggerType,
			}
			if outDef, ok := p.Manifest.Outputs[p.Stage.Role]; ok {
				emitReq.SchemaVersion = outDef.Version
				if outDef.Adapter != nil {
					emitReq.AdapterKind = outDef.Adapter.Kind
				}
				if outDef.MigrationBriefFile != "" && p.Workdir != "" {
					if err := mseam.CheckContainedPath(p.Workdir, outDef.MigrationBriefFile); err == nil {
						mbFull := filepath.Join(p.Workdir, filepath.FromSlash(outDef.MigrationBriefFile))
						if raw, err := os.ReadFile(mbFull); err == nil && len(raw) <= 64*1024 {
							var mb hoseam.MigrationBrief
							if json.Unmarshal(raw, &mb) == nil {
								emitReq.MigrationBrief = &mb
							}
						}
					}
				}
			}
			for _, k := range []string{"release_tag", "version", "api_version"} {
				if v, ok := pl[k].(string); ok && v != "" {
					emitReq.ReleaseTag = v
					break
				}
			}
			env, _, err := b.Emit(emitReq)
			if err != nil {
				return p, err
			}
			if p.Run.Outputs == nil {
				p.Run.Outputs = map[string]any{}
			}
			p.Run.Outputs["_emitted_handoff_id"] = env.HandoffID
		}
		return next(p)
	})
	return err
}

type bus struct {
	ctx     *cordis.Context
	store   storeseam.Store
	schemas schemaseam.Registry
	ks      ksseam.Store
	redact  redactseam.Scrubber
	policy  policyseam.Service
	loader  mseam.Loader
	engine  engseam.Scheduler
	pause   pauseseam.Controller
	audit   auditseam.Service
}

func newID(prefix string) string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return prefix + "_" + hex.EncodeToString(b[:])
}

func (b *bus) ensureSigningKey() (ed25519.PrivateKey, string, error) {
	raw, err := b.ks.Get("factory.ed25519.priv")
	if err == nil && len(raw) == ed25519.PrivateKeySize {
		priv := ed25519.PrivateKey(raw)
		pub := priv.Public().(ed25519.PublicKey)
		h := sha256.Sum256(pub)
		return priv, "key_" + hex.EncodeToString(h[:8]), nil
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, "", err
	}
	if err := b.ks.Set("factory.ed25519.priv", []byte(priv)); err != nil {
		return nil, "", err
	}
	h := sha256.Sum256(pub)
	return priv, "key_" + hex.EncodeToString(h[:8]), nil
}

func (b *bus) currentEpoch() int {
	db, err := b.store.DB()
	if err != nil {
		return 1
	}
	var e int
	if err := db.QueryRow(`SELECT epoch FROM factory_config WHERE id = 1`).Scan(&e); err == nil && e >= 1 {
		return e
	}
	return 1
}

func (b *bus) nextSequence(factoryID, bayID string, epoch int) int64 {
	db, err := b.store.DB()
	if err != nil {
		return 1
	}
	var maxSeq sql.NullInt64
	_ = db.QueryRow(`SELECT MAX(sequence) FROM handoff_envelopes WHERE source_factory_id = ? AND source_bay_id = ? AND epoch = ?`,
		factoryID, bayID, epoch).Scan(&maxSeq)
	if maxSeq.Valid {
		return maxSeq.Int64 + 1
	}
	return 1
}

func (b *bus) Emit(req hoseam.EmitRequest) (hoseam.Envelope, []hoseam.Delivery, error) {
	// S11: Block secret leakage in release/deploy payloads BEFORE creating an envelope!
	payloadBytes, err := hoseam.CanonicalJSON(req.Payload)
	if err != nil {
		return hoseam.Envelope{}, nil, err
	}
	if b.redact.Scrub(string(payloadBytes)) != string(payloadBytes) {
		return hoseam.Envelope{}, nil, exitcode.Wrap(exitcode.Auth, fmt.Errorf("S11: handoff payload contains unredacted secret material; emission blocked"))
	}

	factoryID := req.FactoryID
	if factoryID == "" {
		factoryID = "local-factory"
	}
	event := req.Event
	if event == "" {
		event = "release"
	}
	runID := req.RunID
	if runID == "" {
		runID = newID("run")
	}
	rootID := req.RootRunID
	if rootID == "" {
		rootID = runID
	}
	schemaID := req.SchemaID
	if schemaID == "" {
		schemaID = fmt.Sprintf("https://faktrios.dev/%s/%s.schema.json", req.BayID, event)
	}
	schemaVer := req.SchemaVersion
	if schemaVer == "" {
		schemaVer = "1.0.0"
	}

	epoch := b.currentEpoch()
	seq := b.nextSequence(factoryID, req.BayID, epoch)
	idempotencyKey := fmt.Sprintf("%s:%s:%s:%s:%d", factoryID, req.BayID, runID, event, seq)
	if req.RunID != "" {
		// P0.5: Deterministic idempotency key per (factory, bay, run, event) prevents duplicate emissions.
		idempotencyKey = fmt.Sprintf("%s:%s:%s:%s", factoryID, req.BayID, req.RunID, event)
		if existingID := b.findEnvelopeByIdempotency(idempotencyKey); existingID != "" {
			if existingEnv, err := b.Get(existingID); err == nil && existingEnv != nil {
				dels, _ := b.Deliveries(existingID)
				return *existingEnv, dels, nil
			}
		}
	}

	hid := newID("ho")
	sum := sha256.Sum256(payloadBytes)
	traceHash := sha256.Sum256([]byte(rootID))

	trigger := req.TriggerType
	if trigger == "" {
		trigger = "cli"
	}
	if req.External {
		trigger = "external-watch"
	}

	env := hoseam.Envelope{
		EnvelopeVersion:     "faktri.handoff/v1",
		HandoffID:           hid,
		IdempotencyKey:      idempotencyKey,
		Event:               event,
		SupersedesHandoffID: req.SupersedesHandoffID,
		Source: hoseam.Source{
			FactoryID:    factoryID,
			BayID:        req.BayID,
			RunID:        runID,
			EmittedAt:    time.Now().UTC().Format(time.RFC3339),
			Epoch:        epoch,
			Sequence:     seq,
			CascadeDepth: req.CascadeDepth,
			RootRunID:    rootID,
			ReleaseTag:   req.ReleaseTag,
			External:     req.External,
		},
		Contract: hoseam.Contract{
			SchemaID:      schemaID,
			SchemaVersion: schemaVer,
			PayloadSHA256: hex.EncodeToString(sum[:]),
			AdapterKind:   req.AdapterKind,
		},
		Payload:        req.Payload,
		MigrationBrief: req.MigrationBrief,
		Provenance: &hoseam.Provenance{
			TriggerType: trigger,
			Trace: &hoseam.Trace{
				TraceID: hex.EncodeToString(traceHash[:16]),
			},
		},
	}

	// Dispatch handoff/emit waterfall so telemetry/attestation plugins can inspect/modify.
	outAny, err := b.ctx.DispatchWaterfall(hoseam.EventEmit, &env, func(p any) (any, error) { return p, nil })
	if err != nil {
		return hoseam.Envelope{}, nil, err
	}
	env = *outAny.(*hoseam.Envelope)

	// Sign canonical envelope (excluding signature) with Ed25519.
	unsigned := env
	unsigned.Signature = nil
	canon, err := hoseam.CanonicalJSON(unsigned)
	if err != nil {
		return hoseam.Envelope{}, nil, err
	}
	priv, keyID, err := b.ensureSigningKey()
	if err != nil {
		return hoseam.Envelope{}, nil, err
	}
	sig := ed25519.Sign(priv, canon)
	env.Signature = &hoseam.Signature{
		Algorithm: "ed25519",
		KeyID:     keyID,
		Value:     base64.RawURLEncoding.EncodeToString(sig),
	}

	// Validate against embedded schemas/handoff-envelope.v1.schema.json (AC-4.1)!
	if err := b.validateEnvelopeSchema(env); err != nil {
		return hoseam.Envelope{}, nil, fmt.Errorf("envelope schema validation failed: %w", err)
	}

	tainted := req.Tainted || req.External
	deliveries, err := b.ingest(env, tainted, false)
	return env, deliveries, err
}

func (b *bus) findEnvelopeByIdempotency(key string) string {
	db, err := b.store.DB()
	if err != nil {
		return ""
	}
	var id string
	_ = db.QueryRow(`SELECT handoff_id FROM handoff_envelopes WHERE idempotency_key = ? LIMIT 1`, key).Scan(&id)
	return id
}

func (b *bus) validateEnvelopeSchema(env hoseam.Envelope) error {
	raw, err := json.Marshal(env)
	if err != nil {
		return err
	}
	var doc any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return err
	}
	findings := b.schemas.ValidateNamed("handoff-envelope.v1.schema.json", doc)
	if len(findings) > 0 {
		var msgs []string
		for _, f := range findings {
			msgs = append(msgs, fmt.Sprintf("%s: %s", f.Path, f.Message))
		}
		return fmt.Errorf("%s", strings.Join(msgs, "; "))
	}
	return nil
}

func (b *bus) Ingest(env hoseam.Envelope, tainted bool) ([]hoseam.Delivery, error) {
	return b.ingest(env, tainted, false)
}

func (b *bus) ingest(env hoseam.Envelope, tainted, allowReplay bool) ([]hoseam.Delivery, error) {
	db, err := b.store.DB()
	if err != nil {
		return nil, err
	}
	// P0.5: Idempotent delivery — duplicate handoff_id or idempotency_key returns existing deliveries without spawning new runs!
	if !allowReplay {
		var existingID string
		_ = db.QueryRow(`SELECT handoff_id FROM handoff_envelopes WHERE handoff_id = ? OR (idempotency_key != '' AND idempotency_key = ?) LIMIT 1`,
			env.HandoffID, env.IdempotencyKey).Scan(&existingID)
		if existingID != "" {
			return b.Deliveries(existingID)
		}
	}

	outAny, err := b.ctx.DispatchWaterfall(hoseam.EventIngest, &env, func(p any) (any, error) { return p, nil })
	if err != nil {
		return nil, err
	}
	env = *outAny.(*hoseam.Envelope)

	envBytes, _ := json.Marshal(env)
	taintI := 0
	if tainted || env.Source.External {
		taintI = 1
	}
	if _, err := db.Exec(`INSERT OR IGNORE INTO handoff_envelopes
		(handoff_id, idempotency_key, event, source_factory_id, source_bay_id, source_run_id, root_run_id, epoch, sequence, supersedes_handoff_id, tainted, withdrawn, envelope_json, emitted_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?)`,
		env.HandoffID, env.IdempotencyKey, env.Event, env.Source.FactoryID, env.Source.BayID,
		env.Source.RunID, env.Source.RootRunID, maxInt(env.Source.Epoch, 1), max64(env.Source.Sequence, 1),
		env.SupersedesHandoffID, taintI, string(envBytes), env.Source.EmittedAt); err != nil {
		return nil, err
	}

	bays, err := b.policy.ListBays()
	if err != nil {
		return nil, err
	}

	var deliveries []hoseam.Delivery
	anyNonApprove := false
	for _, bay := range bays {
		if bay.Status != "active" || bay.ID == env.Source.BayID {
			continue
		}
		lm, err := b.loader.LoadBytes(bay.ManifestPath, []byte(bay.ManifestYAML))
		if err != nil {
			continue
		}
		for _, dep := range lm.Manifest.Deps {
			if !depMatchesProvider(dep, env.Source.BayID) {
				continue
			}
			if !depSubscribesEvent(dep, env.Event) {
				continue
			}

			// P0.5: Guard against duplicate delivery rows for the same (handoff_id, target_bay_id).
			if !allowReplay {
				var dupCount int
				_ = db.QueryRow(`SELECT COUNT(1) FROM handoff_deliveries WHERE handoff_id = ? AND target_bay_id = ?`, env.HandoffID, bay.ID).Scan(&dupCount)
				if dupCount > 0 {
					continue
				}
			}

			mode := dep.EffectiveMode(env.Event)
			del := hoseam.Delivery{
				ID:          newID("del"),
				HandoffID:   env.HandoffID,
				TargetBayID: bay.ID,
				Mode:        mode,
				Tainted:     tainted || env.Source.External,
				CreatedAt:   time.Now().UTC().Format(time.RFC3339),
			}

			// P0.4 / N11: Validate consumer input_schema BEFORE triggering any execution or approval!
			if schemaMap, ok := dep.EffectiveInputSchema(env.Event).(map[string]any); ok && len(schemaMap) > 0 {
				if findings := b.schemas.ValidateSchema(schemaMap, env.Payload); len(findings) > 0 {
					var msgs []string
					for _, f := range findings {
						msgs = append(msgs, fmt.Sprintf("%s: %s", f.Path, f.Message))
					}
					reason := strings.Join(msgs, "; ")
					del.Status = "schema_mismatch"
					b.insertDelivery(del)
					deliveries = append(deliveries, del)
					_, _ = b.audit.Append("svc_handoff", "service", "handoff_schema_mismatch", del.ID, map[string]any{
						"handoff_id": env.HandoffID,
						"target_bay": bay.ID,
						"reason":     reason,
					})
					if ch, ok := cordis.Use[chseam.Registry](b.ctx, chseam.ServiceKey); ok {
						ch.Notify(notifyTargetsForBay(lm.Manifest.Notifications, "on_failure"), chseam.Notification{
							Event:   "on_failure",
							BayID:   bay.ID,
							Summary: fmt.Sprintf("Handoff %s from %s failed consumer schema validation: %s", env.HandoffID, env.Source.BayID, reason),
						})
					}
					if rc, ok := cordis.Use[rcseam.Ledger](b.ctx, rcseam.ServiceKey); ok {
						_, _ = rc.Record(rcseam.Receipt{
							HandoffID:  env.HandoffID,
							DeliveryID: del.ID,
							Responder:  rcseam.Responder{BayID: bay.ID},
							Outcome:    "schema_mismatch",
							Summary:    reason,
						})
					}
					continue
				}
			}

			// F4 / P0.6: Evaluate when filter expression with full JSONPath support (fail closed on syntax error).
			if when := dep.EffectiveWhen(env.Event); when != "" {
				matched, err := evalWhenExpr(when, env)
				if err != nil || !matched {
					del.Status = "filtered_out"
					b.insertDelivery(del)
					deliveries = append(deliveries, del)
					continue
				}
			}

			// F5/N14: Check link/bay/factory pause scope.
			if paused, _ := b.pause.IsLinkPaused(env.Source.BayID, bay.ID); paused != nil {
				del.Status = "paused_queued"
				b.insertDelivery(del)
				deliveries = append(deliveries, del)
				continue
			}

			// P0.3: mode == notify records notification ONLY and NEVER triggers a consumer run!
			if mode == "notify" {
				del.Status = "notified"
				b.insertDelivery(del)
				deliveries = append(deliveries, del)
				anyNonApprove = true
				if ch, ok := cordis.Use[chseam.Registry](b.ctx, chseam.ServiceKey); ok {
					ch.Notify(notifyTargetsForBay(lm.Manifest.Notifications, "on_release"), chseam.Notification{
						Event:   "handoff_notify",
						BayID:   bay.ID,
						Summary: fmt.Sprintf("Notified %s of %s handoff %s from %s", bay.ID, env.Event, env.HandoffID, env.Source.BayID),
					})
				}
				_, _ = b.audit.Append("svc_handoff", "service", "handoff_notified", del.ID, map[string]any{
					"handoff_id": env.HandoffID,
					"target_bay": bay.ID,
					"source_bay": env.Source.BayID,
				})
				continue
			}

			// N3: mode == approve pauses as pending_approval and NEVER updates latest_handoffs!
			if mode == "approve" {
				del.Status = "pending_approval"
				b.insertDelivery(del)
				deliveries = append(deliveries, del)
				continue
			}

			anyNonApprove = true
			// F3: deps_sync: all waits until every required upstream bay has a latest handoff.
			if lm.Manifest.DepsSync != nil && lm.Manifest.DepsSync.Strategy == "all" {
				b.setLatest(env.Source.BayID, env.HandoffID)
				if !b.allRequiredDepsPresent(lm.Manifest.Deps) {
					del.Status = "waiting_sync"
					b.insertDelivery(del)
					deliveries = append(deliveries, del)
					continue
				}
			}

			// Dispatch dependent bay run with mapped inputs + migration_brief (G5).
			// Insert delivery row first so synchronous auto-receipts (P0.7) resolve the real delivery ID!
			del.Status = "delivering"
			b.insertDelivery(del)
			runID, err := b.dispatchDependentRun(bay.ID, dep, env)
			if err != nil {
				del.Status = "failed"
			} else {
				del.Status = "delivered"
				del.RunID = runID
			}
			_, _ = db.Exec(`UPDATE handoff_deliveries SET status = ?, run_id = ? WHERE id = ?`, del.Status, del.RunID, del.ID)
			deliveries = append(deliveries, del)
		}
	}

	// N3: Update latest_handoffs ONLY if no consumer was gated on mode:approve (or if auto/notify/no gated dependents).
	if anyNonApprove || len(deliveries) == 0 {
		b.setLatest(env.Source.BayID, env.HandoffID)
	}
	_, _ = b.audit.Append("svc_handoff", "service", "handoff_emitted", env.HandoffID, map[string]any{
		"source_bay": env.Source.BayID,
		"event":      env.Event,
		"deliveries": len(deliveries),
	})
	return deliveries, nil
}

func notifyTargetsForBay(n *mseam.Notifications, kind string) []string {
	if n != nil {
		switch kind {
		case "on_failure":
			if len(n.OnFailure) > 0 {
				return n.OnFailure
			}
		case "on_release":
			if len(n.OnRelease) > 0 {
				return n.OnRelease
			}
		}
	}
	return []string{"cli:stdout"}
}

func (b *bus) dispatchDependentRun(targetBay string, dep mseam.Dependency, env hoseam.Envelope) (string, error) {
	inputs := map[string]any{
		"handoff_id": env.HandoffID,
		"source_bay": env.Source.BayID,
		"event":      env.Event,
		"payload":    env.Payload,
	}
	for k, path := range dep.EffectiveMap(env.Event) {
		val, _ := resolvePayloadPath(path, env.Payload)
		inputs[k] = val
	}
	if env.MigrationBrief != nil {
		inputs["migration_brief"] = env.MigrationBrief
	}
	run, err := b.engine.Enqueue(engseam.EnqueueRequest{
		BayID:       targetBay,
		RootRunID:   env.Source.RootRunID,
		TriggerType: "bay-handoff",
		InitiatorID: "svc_handoff",
		HandoffID:   env.HandoffID,
		Inputs:      inputs,
		AutoApprove: dep.EffectiveMode(env.Event) == "auto",
	})
	return run.ID, err
}

func (b *bus) ApproveDelivery(deliveryID, actorID string) (hoseam.Delivery, error) {
	db, err := b.store.DB()
	if err != nil {
		return hoseam.Delivery{}, err
	}
	var del hoseam.Delivery
	var taintI int
	err = db.QueryRow(`SELECT id, handoff_id, target_bay_id, mode, status, run_id, tainted, created_at FROM handoff_deliveries WHERE id = ?`, deliveryID).
		Scan(&del.ID, &del.HandoffID, &del.TargetBayID, &del.Mode, &del.Status, &del.RunID, &taintI, &del.CreatedAt)
	if err != nil {
		return hoseam.Delivery{}, err
	}
	del.Tainted = taintI == 1
	env, err := b.Get(del.HandoffID)
	if err != nil || env == nil {
		return hoseam.Delivery{}, fmt.Errorf("handoff %q not found", del.HandoffID)
	}
	// Resolve matching consumer dependency config so mappings & mode are preserved.
	depCfg := mseam.Dependency{Mode: "auto"}
	if bay, err := b.policy.GetBay(del.TargetBayID); err == nil && bay != nil {
		if lm, err := b.loader.LoadBytes(bay.ManifestPath, []byte(bay.ManifestYAML)); err == nil {
			for _, d := range lm.Manifest.Deps {
				if depMatchesProvider(d, env.Source.BayID) && depSubscribesEvent(d, env.Event) {
					depCfg = d
					break
				}
			}
		}
	}
	// Now that approved, update latest_handoffs (N3) and dispatch dependent run!
	b.setLatest(env.Source.BayID, env.HandoffID)
	runID, err := b.dispatchDependentRun(del.TargetBayID, depCfg, *env)
	if err != nil {
		return del, err
	}
	del.Status = "delivered"
	del.RunID = runID
	_, _ = db.Exec(`UPDATE handoff_deliveries SET status = 'delivered', run_id = ? WHERE id = ?`, runID, del.ID)
	_, _ = b.audit.Append(actorID, "approver", "handoff_delivery_approved", del.ID, map[string]any{"handoff_id": del.HandoffID, "run_id": runID})
	return del, nil
}

func (b *bus) DrainPausedLink(providerBayID, consumerBayID string) (int, error) {
	db, err := b.store.DB()
	if err != nil {
		return 0, err
	}
	rows, err := db.Query(`SELECT d.id, d.handoff_id, d.target_bay_id FROM handoff_deliveries d
		JOIN handoff_envelopes e ON e.handoff_id = d.handoff_id
		WHERE d.status = 'paused_queued' AND (? = '' OR e.source_bay_id = ?) AND (? = '' OR d.target_bay_id = ?)
		ORDER BY d.rowid ASC`, providerBayID, providerBayID, consumerBayID, consumerBayID)
	if err != nil {
		return 0, err
	}
	type item struct{ id, hid, target string }
	var pending []item
	for rows.Next() {
		var it item
		if rows.Scan(&it.id, &it.hid, &it.target) == nil {
			pending = append(pending, it)
		}
	}
	_ = rows.Close()

	drained := 0
	for _, it := range pending {
		env, err := b.Get(it.hid)
		if err != nil || env == nil {
			continue
		}
		depCfg := mseam.Dependency{Mode: "auto"}
		if bay, err := b.policy.GetBay(it.target); err == nil && bay != nil {
			if lm, err := b.loader.LoadBytes(bay.ManifestPath, []byte(bay.ManifestYAML)); err == nil {
				for _, d := range lm.Manifest.Deps {
					if depMatchesProvider(d, env.Source.BayID) && depSubscribesEvent(d, env.Event) {
						depCfg = d
						break
					}
				}
			}
		}
		runID, err := b.dispatchDependentRun(it.target, depCfg, *env)
		if err == nil {
			_, _ = db.Exec(`UPDATE handoff_deliveries SET status = 'delivered', run_id = ? WHERE id = ?`, runID, it.id)
			drained++
		}
	}
	return drained, nil
}

func (b *bus) Replay(handoffID string) ([]hoseam.Delivery, error) {
	env, err := b.Get(handoffID)
	if err != nil || env == nil {
		return nil, fmt.Errorf("handoff %q not found", handoffID)
	}
	return b.ingest(*env, env.Source.External, true)
}

func (b *bus) Get(handoffID string) (*hoseam.Envelope, error) {
	db, err := b.store.DB()
	if err != nil {
		return nil, err
	}
	var raw string
	err = db.QueryRow(`SELECT envelope_json FROM handoff_envelopes WHERE handoff_id = ?`, handoffID).Scan(&raw)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var env hoseam.Envelope
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		return nil, err
	}
	return &env, nil
}

func (b *bus) Ledger(bayID string, limit int) ([]hoseam.Envelope, error) {
	db, err := b.store.DB()
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 50
	}
	q := `SELECT envelope_json FROM handoff_envelopes`
	var args []any
	if bayID != "" {
		q += ` WHERE source_bay_id = ?`
		args = append(args, bayID)
	}
	q += ` ORDER BY rowid DESC LIMIT ?`
	args = append(args, limit)
	rows, err := db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []hoseam.Envelope
	for rows.Next() {
		var raw string
		if rows.Scan(&raw) == nil {
			var env hoseam.Envelope
			if json.Unmarshal([]byte(raw), &env) == nil {
				out = append(out, env)
			}
		}
	}
	return out, rows.Err()
}

func (b *bus) Deliveries(handoffID string) ([]hoseam.Delivery, error) {
	db, err := b.store.DB()
	if err != nil {
		return nil, err
	}
	rows, err := db.Query(`SELECT id, handoff_id, target_bay_id, mode, status, run_id, tainted, created_at FROM handoff_deliveries WHERE handoff_id = ? ORDER BY rowid ASC`, handoffID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []hoseam.Delivery
	for rows.Next() {
		var d hoseam.Delivery
		var ti int
		if rows.Scan(&d.ID, &d.HandoffID, &d.TargetBayID, &d.Mode, &d.Status, &d.RunID, &ti, &d.CreatedAt) == nil {
			d.Tainted = ti == 1
			out = append(out, d)
		}
	}
	return out, rows.Err()
}

func (b *bus) Latest(providerBayID string) (*hoseam.Envelope, error) {
	db, err := b.store.DB()
	if err != nil {
		return nil, err
	}
	var hid string
	err = db.QueryRow(`SELECT handoff_id FROM latest_handoffs WHERE provider_bay_id = ?`, providerBayID).Scan(&hid)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return b.Get(hid)
}

func (b *bus) MarkWithdrawn(handoffID string) error {
	db, err := b.store.DB()
	if err != nil {
		return err
	}
	_, err = db.Exec(`UPDATE handoff_envelopes SET withdrawn = 1 WHERE handoff_id = ?`, handoffID)
	if err != nil {
		return err
	}
	_, _ = db.Exec(`UPDATE handoff_deliveries SET status = 'withdrawn' WHERE handoff_id = ? AND status IN ('pending_approval', 'paused_queued', 'waiting_sync')`, handoffID)
	return nil
}

func (b *bus) IsWithdrawn(handoffID string) bool {
	db, err := b.store.DB()
	if err != nil {
		return false
	}
	var w int
	if err := db.QueryRow(`SELECT withdrawn FROM handoff_envelopes WHERE handoff_id = ?`, handoffID).Scan(&w); err == nil {
		return w == 1
	}
	return false
}

func (b *bus) setLatest(providerBayID, handoffID string) {
	if db, err := b.store.DB(); err == nil {
		_, _ = db.Exec(`INSERT INTO latest_handoffs (provider_bay_id, handoff_id, updated_at) VALUES (?, ?, ?)
			ON CONFLICT(provider_bay_id) DO UPDATE SET handoff_id=excluded.handoff_id, updated_at=excluded.updated_at`,
			providerBayID, handoffID, time.Now().UTC().Format(time.RFC3339))
	}
}

func (b *bus) insertDelivery(d hoseam.Delivery) {
	if db, err := b.store.DB(); err == nil {
		ti := 0
		if d.Tainted {
			ti = 1
		}
		_, _ = db.Exec(`INSERT INTO handoff_deliveries (id, handoff_id, target_bay_id, mode, status, run_id, tainted, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			d.ID, d.HandoffID, d.TargetBayID, d.Mode, d.Status, d.RunID, ti, d.CreatedAt)
	}
}

func (b *bus) allRequiredDepsPresent(deps []mseam.Dependency) bool {
	for _, d := range deps {
		if d.Bay == "" {
			continue
		}
		if env, _ := b.Latest(d.Bay); env == nil {
			return false
		}
	}
	return true
}

func depMatchesProvider(dep mseam.Dependency, sourceBay string) bool {
	if dep.Bay == sourceBay {
		return true
	}
	if dep.External != nil && dep.Alias == sourceBay {
		return true
	}
	return false
}

func depSubscribesEvent(dep mseam.Dependency, event string) bool {
	if _, ok := dep.Events[event]; ok {
		return true
	}
	if len(dep.On) == 0 && len(dep.Events) == 0 {
		return event == "release"
	}
	for _, e := range dep.On {
		if e == event {
			return true
		}
	}
	return false
}

func evalWhenExpr(expr string, env hoseam.Envelope) (bool, error) {
	root := map[string]any{
		"event":   env.Event,
		"source":  map[string]any{"bay_id": env.Source.BayID, "factory_id": env.Source.FactoryID, "release_tag": env.Source.ReleaseTag},
		"payload": env.Payload,
	}
	for k, v := range env.Payload {
		if _, exists := root[k]; !exists {
			root[k] = v
		}
	}
	vars := map[string]any{
		"event":         env.Event,
		"run.event":     env.Event,
		"trigger.event": env.Event,
		"source.bay_id": env.Source.BayID,
		"payload":       env.Payload,
		"$":             root,
	}
	return whenexpr.Eval(expr, vars)
}

func resolvePayloadPath(path string, payload map[string]any) (any, bool) {
	p := strings.TrimSpace(path)
	if strings.HasPrefix(p, "$.payload.") {
		p = "$." + strings.TrimPrefix(p, "$.payload.")
	}
	return whenexpr.ResolveJSONPath(p, payload)
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
