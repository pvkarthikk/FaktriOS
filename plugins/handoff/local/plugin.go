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
	appseam "github.com/pvkarthikk/FaktriOS/internal/seams/approval"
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
	traceseam "github.com/pvkarthikk/FaktriOS/internal/seams/trace"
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
			if p.Run.ApprovalID != "" {
				if ap, ok := cordis.Use[appseam.Service](b.ctx, appseam.ServiceKey); ok {
					if a, aErr := ap.Get(p.Run.ApprovalID); aErr == nil && a != nil && a.Status == "approved" {
						dig := strings.TrimPrefix(a.BoundDigest, "sha256:")
						role := a.ApproverRole
						if role == "" {
							role = "approver"
						}
						authMethod := a.AuthMethod
						if authMethod == "" {
							authMethod = "cli-session"
						}
						if len(dig) == 64 && authMethod != "mcp-session" {
							emitReq.Approver = &hoseam.Approver{
								PrincipalID:    a.DecidedBy,
								Role:           role,
								AuthMethod:     authMethod,
								ApprovedAt:     a.DecidedAt,
								ApprovalID:     a.ID,
								ApprovedDigest: dig,
								SelfApproved:   a.SelfApproved,
							}
						}
					}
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

	hid := hoseam.NewULID()
	sum := sha256.Sum256(payloadBytes)

	trigger := normalizeEnvelopeTriggerType(req.TriggerType)
	if req.External {
		trigger = "external-watch"
	}

	if req.Approver != nil {
		dig := strings.TrimPrefix(req.Approver.ApprovedDigest, "sha256:")
		if req.Approver.ApprovalID == "" || len(dig) != 64 || !isHexString(dig) {
			return hoseam.Envelope{}, nil, fmt.Errorf("SPEC-11: provenance.approver requires both approval_id and 64-hex approved_digest before sealing")
		}
		if req.Approver.AuthMethod == "mcp-session" {
			return hoseam.Envelope{}, nil, fmt.Errorf("N2/SPEC-11: mcp-session cannot sign provenance.approver")
		}
		cp := *req.Approver
		cp.ApprovedDigest = strings.ToLower(dig)
		req.Approver = &cp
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
			Approver:    req.Approver,
			Trace: &hoseam.Trace{
				TraceID: traceseam.TraceIDFor(rootID),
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
	deliveries, err := b.ingest(env, tainted, false, req.DeferDelivery)
	if err == nil && b.ctx != nil {
		b.ctx.Emit(hoseam.EventEmitted, env)
	}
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
	return b.ingest(env, tainted, false, false)
}

func (b *bus) ingest(env hoseam.Envelope, tainted, allowReplay, deferDelivery bool) ([]hoseam.Delivery, error) {
	db, err := b.store.DB()
	if err != nil {
		return nil, err
	}
	// SPEC-10: New handoff IDs must be canonical ULIDs. Historical ho_* records already
	// persisted in SQLite remain readable/replayable when allowReplay is true.
	if !hoseam.IsValidULID(env.HandoffID) {
		if allowReplay && hoseam.IsLegacyHandoffID(env.HandoffID) {
			var persisted int
			_ = db.QueryRow(`SELECT COUNT(1) FROM handoff_envelopes WHERE handoff_id = ?`, env.HandoffID).Scan(&persisted)
			if persisted == 0 {
				return nil, fmt.Errorf("SPEC-10: legacy handoff_id %q is not a persisted historical record", env.HandoffID)
			}
		} else {
			return nil, fmt.Errorf("SPEC-10: invalid handoff_id %q (expected 26-char canonical ULID)", env.HandoffID)
		}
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

	// SPEC-07 / N11: Validate withdraw origin BEFORE persisting or fanning out.
	if env.Event == "withdraw" && env.SupersedesHandoffID != "" {
		if orig, err := b.Get(env.SupersedesHandoffID); err == nil && orig != nil {
			if orig.Source.BayID != env.Source.BayID || (orig.Source.FactoryID != "" && env.Source.FactoryID != "" && orig.Source.FactoryID != env.Source.FactoryID) {
				_, _ = b.audit.Append("svc_handoff", "service", "withdraw_origin_mismatch", env.SupersedesHandoffID, map[string]any{
					"withdraw_handoff_id": env.HandoffID,
					"claimed_factory":     env.Source.FactoryID,
					"claimed_bay":         env.Source.BayID,
					"actual_factory":      orig.Source.FactoryID,
					"actual_bay":          orig.Source.BayID,
				})
				return nil, fmt.Errorf("403 withdraw_origin_mismatch: %s/%s cannot withdraw %s emitted by %s/%s",
					env.Source.FactoryID, env.Source.BayID, env.SupersedesHandoffID, orig.Source.FactoryID, orig.Source.BayID)
			}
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

	if env.Event == "withdraw" && env.SupersedesHandoffID != "" {
		_ = b.MarkWithdrawn(env.SupersedesHandoffID)
		// Q3 / SPEC-07: Cancel any queued/non-terminal runs triggered by the withdrawn handoff.
		rows, qErr := db.Query(`SELECT id FROM runs WHERE handoff_id = ? AND status NOT IN ('completed', 'failed', 'canceled', 'rejected')`, env.SupersedesHandoffID)
		if qErr == nil {
			var runIDs []string
			for rows.Next() {
				var rid string
				if rows.Scan(&rid) == nil {
					runIDs = append(runIDs, rid)
				}
			}
			_ = rows.Close()
			if eng, ok := cordis.Use[engseam.Scheduler](b.ctx, engseam.ServiceKey); ok {
				for _, rid := range runIDs {
					_ = eng.Cancel(rid, "handoff_withdrawn")
				}
			}
		}
	}

	if deferDelivery {
		return nil, nil
	}
	deliveries, err := b.fanOut(env, tainted, allowReplay, nil)
	return deliveries, err
}

// DeliverToBays delivers an existing handoff envelope strictly to the specified target bays (G7 staged rollout waves).
func (b *bus) DeliverToBays(handoffID string, targetBays []string) ([]hoseam.Delivery, error) {
	if len(targetBays) == 0 {
		return nil, nil
	}
	env, err := b.Get(handoffID)
	if err != nil || env == nil {
		return nil, fmt.Errorf("handoff %q not found", handoffID)
	}
	allowSet := make(map[string]bool, len(targetBays))
	for _, tb := range targetBays {
		allowSet[tb] = true
	}
	return b.fanOut(*env, env.Source.External, false, allowSet)
}

func (b *bus) fanOut(env hoseam.Envelope, tainted, allowReplay bool, onlyBays map[string]bool) ([]hoseam.Delivery, error) {
	db, err := b.store.DB()
	if err != nil {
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
		if onlyBays != nil && !onlyBays[bay.ID] {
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

			del, nonApprove := b.deliverOne(bay.ID, lm.Manifest, dep, env, tainted)
			if nonApprove {
				anyNonApprove = true
			}
			deliveries = append(deliveries, del)
		}
	}

	// N3 / Item 07 / Item 08: Update global latest_handoffs ONLY for non-withdraw accepted handoffs (not notify-only or approve-only).
	if onlyBays == nil && env.Event != "withdraw" && (anyNonApprove || len(deliveries) == 0) {
		b.setLatest(env.Source.BayID, env.HandoffID)
	}
	_, _ = b.audit.Append("svc_handoff", "service", "handoff_emitted", env.HandoffID, map[string]any{
		"source_bay": env.Source.BayID,
		"event":      env.Event,
		"deliveries": len(deliveries),
		"wave_only":  onlyBays != nil,
	})
	return deliveries, nil
}

func (b *bus) createDeliveryApproval(del *hoseam.Delivery, env hoseam.Envelope, m mseam.Manifest) {
	ap, ok := cordis.Use[appseam.Service](b.ctx, appseam.ServiceKey)
	if !ok {
		return
	}
	unsigned := env
	unsigned.Signature = nil
	canon, err := hoseam.CanonicalJSON(unsigned)
	if err != nil {
		canon, _ = json.Marshal(env)
	}
	sum := sha256.Sum256(canon)
	digest := "sha256:" + hex.EncodeToString(sum[:])
	apr, err := ap.CreateCombined(appseam.CreateRequest{
		RunID:        del.ID,
		BayID:        del.TargetBayID,
		Kind:         "handoff_delivery",
		BoundDigest:  digest,
		InitiatorIDs: []string{env.Source.BayID},
	})
	if err == nil {
		del.ApprovalID = apr.ID
		if ch, ok := cordis.Use[chseam.Registry](b.ctx, chseam.ServiceKey); ok {
			ch.Notify(notifyTargetsForBay(m.Notifications, "on_approval"), chseam.Notification{
				Event:   "on_approval_needed",
				BayID:   del.TargetBayID,
				Summary: fmt.Sprintf("Handoff %s from %s requires approval (%s / %s)", env.HandoffID, env.Source.BayID, del.ID, apr.ID),
			})
		}
	}
}

func (b *bus) deliverOne(targetBay string, m mseam.Manifest, dep mseam.Dependency, env hoseam.Envelope, tainted bool) (hoseam.Delivery, bool) {
	db, _ := b.store.DB()
	mode := dep.EffectiveMode(env.Event)
	del := hoseam.Delivery{
		ID:          newID("del"),
		HandoffID:   env.HandoffID,
		TargetBayID: targetBay,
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
			_, _ = b.audit.Append("svc_handoff", "service", "handoff_schema_mismatch", del.ID, map[string]any{
				"handoff_id": env.HandoffID,
				"target_bay": targetBay,
				"reason":     reason,
			})
			if ch, ok := cordis.Use[chseam.Registry](b.ctx, chseam.ServiceKey); ok {
				ch.Notify(notifyTargetsForBay(m.Notifications, "on_failure"), chseam.Notification{
					Event:   "on_failure",
					BayID:   targetBay,
					Summary: fmt.Sprintf("Handoff %s from %s failed consumer schema validation: %s", env.HandoffID, env.Source.BayID, reason),
				})
			}
			if rc, ok := cordis.Use[rcseam.Ledger](b.ctx, rcseam.ServiceKey); ok {
				_, _ = rc.Record(rcseam.Receipt{
					HandoffID:  env.HandoffID,
					DeliveryID: del.ID,
					Responder:  rcseam.Responder{BayID: targetBay},
					Outcome:    "schema_mismatch",
					Summary:    reason,
				})
			}
			return del, false
		}
	}

	// F4 / P0.6: Evaluate when filter expression with full JSONPath support (fail closed on syntax error).
	if when := dep.EffectiveWhen(env.Event); when != "" {
		matched, err := evalWhenExpr(when, env)
		if err != nil || !matched {
			del.Status = "filtered_out"
			b.insertDelivery(del)
			return del, false
		}
	}

	// F5/N14 / SPEC-08: Check link/bay/factory pause scope (supports both factory/bay and bare bay keys).
	linkProvider := env.Source.BayID
	if env.Source.FactoryID != "" && env.Source.FactoryID != "local-factory" {
		linkProvider = env.Source.FactoryID + "/" + env.Source.BayID
	}
	if paused, _ := b.pause.IsLinkPaused(linkProvider, targetBay); paused != nil {
		del.Status = "paused_queued"
		b.insertDelivery(del)
		return del, false
	}

	// P0.3 / Item 07: mode == notify records notification ONLY, NEVER updates latest state, and NEVER triggers a consumer run!
	if mode == "notify" {
		del.Status = "notified"
		b.insertDelivery(del)
		if ch, ok := cordis.Use[chseam.Registry](b.ctx, chseam.ServiceKey); ok {
			ch.Notify(notifyTargetsForBay(m.Notifications, "on_release"), chseam.Notification{
				Event:   "handoff_notify",
				BayID:   targetBay,
				Summary: fmt.Sprintf("Notified %s of %s handoff %s from %s", targetBay, env.Event, env.HandoffID, env.Source.BayID),
			})
		}
		_, _ = b.audit.Append("svc_handoff", "service", "handoff_notified", del.ID, map[string]any{
			"handoff_id": env.HandoffID,
			"target_bay": targetBay,
			"source_bay": env.Source.BayID,
		})
		return del, false
	}

	// N3 / P1.14: mode == approve creates a real approval record, pauses as pending_approval, and NEVER updates latest_handoffs!
	if mode == "approve" {
		del.Status = "pending_approval"
		b.createDeliveryApproval(&del, env, m)
		b.insertDelivery(del)
		return del, false
	}

	// P1.16 / Item 08 / SPEC-07: Update per-consumer latest handoff for accepted auto release/deploy delivery (never withdraw),
	// enforcing monotonic (epoch, sequence) ordering for release/deploy only.
	if env.Event != "withdraw" {
		if stale := b.setConsumerLatestSeq(targetBay, env.Source.BayID, env.HandoffID, env.Source.Epoch, env.Source.Sequence, ""); stale {
			del.Status = "stale_ignored"
			b.insertDelivery(del)
			return del, false
		}
	}

	// F3 / P1.16 / SPEC-03: deps_sync: all waits until every required/wait_for upstream bay has a fresh accepted non-withdrawn handoff.
	var siblings map[string]*hoseam.Envelope
	if env.Event != "withdraw" && m.DepsSync != nil && m.DepsSync.Strategy == "all" {
		ready, sibs := b.checkConsumerSync(targetBay, m, env)
		if !ready {
			del.Status = "waiting_sync"
			b.insertDelivery(del)
			return del, true
		}
		siblings = sibs
	}

	// Dispatch dependent bay run with mapped inputs + hydrated siblings + migration_brief (G5).
	// Insert delivery row first so synchronous auto-receipts (P0.7) resolve the real delivery ID!
	del.Status = "delivering"
	b.insertDelivery(del)
	runID, err := b.dispatchDependentRun(targetBay, m, dep, env, siblings)
	if err != nil {
		del.Status = "failed"
	} else {
		del.Status = "delivered"
		del.RunID = runID
	}
	if db != nil {
		_, _ = db.Exec(`UPDATE handoff_deliveries SET status = ?, run_id = ? WHERE id = ?`, del.Status, del.RunID, del.ID)
	}
	// If this arrival completed a deps_sync: all barrier, release any earlier waiting_sync deliveries for this consumer.
	if m.DepsSync != nil && m.DepsSync.Strategy == "all" && del.Status == "delivered" {
		b.markWaitingSyncReleased(targetBay, runID)
	}
	return del, true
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
		case "on_approval":
			if len(n.OnApprovalNeeded) > 0 {
				return n.OnApprovalNeeded
			}
		}
	}
	return []string{"cli:stdout"}
}

func (b *bus) dispatchDependentRun(targetBay string, m mseam.Manifest, dep mseam.Dependency, env hoseam.Envelope, siblings map[string]*hoseam.Envelope) (string, error) {
	inputs := map[string]any{
		"handoff_id": env.HandoffID,
		"source_bay": env.Source.BayID,
		"event":      env.Event,
		"payload":    env.Payload,
	}
	// P1.16: Hydrate sibling payloads & mapped inputs for multi-bay sync.
	if len(siblings) == 0 && len(m.Deps) > 1 {
		siblings = b.collectFreshSiblings(targetBay, m, env)
	}
	if len(siblings) > 0 {
		sibMap := make(map[string]any, len(siblings))
		for _, sd := range m.Deps {
			sibEnv, ok := siblings[sd.Bay]
			if !ok || sibEnv == nil {
				continue
			}
			alias := sd.Alias
			if alias == "" {
				alias = sd.Bay
			}
			sibMap[alias] = map[string]any{
				"handoff_id": sibEnv.HandoffID,
				"bay_id":     sibEnv.Source.BayID,
				"event":      sibEnv.Event,
				"payload":    sibEnv.Payload,
			}
			for k, path := range sd.EffectiveMap(sibEnv.Event) {
				if val, found := hoseam.ResolveEnvelopePath(path, *sibEnv); found {
					inputs[k] = val
				}
			}
		}
		inputs["siblings"] = sibMap
	}
	for k, path := range dep.EffectiveMap(env.Event) {
		val, _ := hoseam.ResolveEnvelopePath(path, env)
		inputs[k] = val
	}
	if env.MigrationBrief != nil {
		inputs["migration_brief"] = env.MigrationBrief
	}
	bayDefault := ""
	if m.Bay.AssemblyLines != nil {
		bayDefault = m.Bay.AssemblyLines.DefaultMode
	}
	run, err := b.engine.Enqueue(engseam.EnqueueRequest{
		BayID:       targetBay,
		RootRunID:   env.Source.RootRunID,
		TriggerType: "bay-handoff",
		InitiatorID: "svc_handoff",
		HandoffID:   env.HandoffID,
		Mode:        dep.EffectiveExecutionMode(env.Event, bayDefault),
		Inputs:      inputs,
		AutoApprove: dep.EffectiveMode(env.Event) == "auto",
	})
	return run.ID, err
}

func (b *bus) findDepConfig(targetBay, sourceBay, event string) (mseam.Manifest, mseam.Dependency, bool) {
	if bay, err := b.policy.GetBay(targetBay); err == nil && bay != nil {
		if lm, err := b.loader.LoadBytes(bay.ManifestPath, []byte(bay.ManifestYAML)); err == nil {
			for _, d := range lm.Manifest.Deps {
				if depMatchesProvider(d, sourceBay) && depSubscribesEvent(d, event) {
					return lm.Manifest, d, true
				}
			}
			return lm.Manifest, mseam.Dependency{Mode: "approve"}, false
		}
	}
	return mseam.Manifest{}, mseam.Dependency{Mode: "approve"}, false
}

func (b *bus) ApproveDelivery(deliveryID, actorID string) (hoseam.Delivery, error) {
	db, err := b.store.DB()
	if err != nil {
		return hoseam.Delivery{}, err
	}
	var del hoseam.Delivery
	var taintI int
	err = db.QueryRow(`SELECT id, handoff_id, target_bay_id, mode, status, run_id, approval_id, tainted, created_at
		FROM handoff_deliveries WHERE id = ? OR (approval_id != '' AND approval_id = ?) LIMIT 1`, deliveryID, deliveryID).
		Scan(&del.ID, &del.HandoffID, &del.TargetBayID, &del.Mode, &del.Status, &del.RunID, &del.ApprovalID, &taintI, &del.CreatedAt)
	if err != nil {
		return hoseam.Delivery{}, err
	}
	del.Tainted = taintI == 1
	if del.Status != "pending_approval" {
		return del, fmt.Errorf("handoff delivery %s is %s, not pending_approval", del.ID, del.Status)
	}
	if del.ApprovalID != "" {
		if ap, ok := cordis.Use[appseam.Service](b.ctx, appseam.ServiceKey); ok {
			if existing, err := ap.Get(del.ApprovalID); err == nil && existing != nil && existing.Status == "pending" {
				if _, err := ap.Decide(del.ApprovalID, existing.BoundDigest, actorID, true, "approved via handoff delivery"); err != nil {
					return del, err
				}
			}
		}
	}
	env, err := b.Get(del.HandoffID)
	if err != nil || env == nil {
		return hoseam.Delivery{}, fmt.Errorf("handoff %q not found", del.HandoffID)
	}
	// SPEC-03: Withdrawn handoff cannot be accepted or satisfy deps_sync.
	if b.IsWithdrawn(del.HandoffID) {
		del.Status = "withdrawn"
		_, _ = db.Exec(`UPDATE handoff_deliveries SET status = 'withdrawn' WHERE id = ?`, del.ID)
		return del, fmt.Errorf("handoff %s was withdrawn", del.HandoffID)
	}
	m, depCfg, _ := b.findDepConfig(del.TargetBayID, env.Source.BayID, env.Event)
	// P1.14 / N3 / SPEC-07 / SPEC-11: Now that approved, update per-consumer latest (storing approval_id separately;
	// envelope_json stays byte-identical!) and check deps_sync: all barrier BEFORE dispatching.
	if env.Event != "withdraw" {
		if stale := b.setConsumerLatestSeq(del.TargetBayID, env.Source.BayID, env.HandoffID, env.Source.Epoch, env.Source.Sequence, del.ApprovalID); stale {
			del.Status = "stale_ignored"
			_, _ = db.Exec(`UPDATE handoff_deliveries SET status = 'stale_ignored' WHERE id = ?`, del.ID)
			return del, nil
		}
		b.setLatest(env.Source.BayID, env.HandoffID)
	}
	var siblings map[string]*hoseam.Envelope
	if env.Event != "withdraw" && m.DepsSync != nil && m.DepsSync.Strategy == "all" {
		ready, sibs := b.checkConsumerSync(del.TargetBayID, m, *env)
		if !ready {
			del.Status = "waiting_sync"
			_, _ = db.Exec(`UPDATE handoff_deliveries SET status = 'waiting_sync' WHERE id = ?`, del.ID)
			_, _ = b.audit.Append(actorID, "approver", "handoff_delivery_approved_waiting_sync", del.ID, map[string]any{"handoff_id": del.HandoffID, "approval_id": del.ApprovalID})
			return del, nil
		}
		siblings = sibs
	}
	runID, err := b.dispatchDependentRun(del.TargetBayID, m, depCfg, *env, siblings)
	if err != nil {
		return del, err
	}
	del.Status = "delivered"
	del.RunID = runID
	_, _ = db.Exec(`UPDATE handoff_deliveries SET status = 'delivered', run_id = ? WHERE id = ?`, runID, del.ID)
	if siblings != nil {
		b.markWaitingSyncReleased(del.TargetBayID, runID)
	}
	_, _ = b.audit.Append(actorID, "approver", "handoff_delivery_approved", del.ID, map[string]any{"handoff_id": del.HandoffID, "run_id": runID, "approval_id": del.ApprovalID})
	return del, nil
}

func (b *bus) RejectDelivery(deliveryID, actorID, reason string) (hoseam.Delivery, error) {
	db, err := b.store.DB()
	if err != nil {
		return hoseam.Delivery{}, err
	}
	var del hoseam.Delivery
	var taintI int
	err = db.QueryRow(`SELECT id, handoff_id, target_bay_id, mode, status, run_id, approval_id, tainted, created_at
		FROM handoff_deliveries WHERE id = ? OR (approval_id != '' AND approval_id = ?) LIMIT 1`, deliveryID, deliveryID).
		Scan(&del.ID, &del.HandoffID, &del.TargetBayID, &del.Mode, &del.Status, &del.RunID, &del.ApprovalID, &taintI, &del.CreatedAt)
	if err != nil {
		return hoseam.Delivery{}, err
	}
	del.Tainted = taintI == 1
	if del.Status != "pending_approval" {
		return del, fmt.Errorf("handoff delivery %s is %s, not pending_approval", del.ID, del.Status)
	}
	if reason == "" {
		reason = "handoff delivery rejected"
	}
	if del.ApprovalID != "" {
		if ap, ok := cordis.Use[appseam.Service](b.ctx, appseam.ServiceKey); ok {
			if existing, err := ap.Get(del.ApprovalID); err == nil && existing != nil && existing.Status == "pending" {
				if _, err := ap.Decide(del.ApprovalID, "", actorID, false, reason); err != nil {
					return del, err
				}
			}
		}
	}
	del.Status = "rejected"
	_, _ = db.Exec(`UPDATE handoff_deliveries SET status = 'rejected' WHERE id = ?`, del.ID)
	if rc, ok := cordis.Use[rcseam.Ledger](b.ctx, rcseam.ServiceKey); ok {
		_, _ = rc.Record(rcseam.Receipt{
			HandoffID:  del.HandoffID,
			DeliveryID: del.ID,
			Responder:  rcseam.Responder{BayID: del.TargetBayID},
			Outcome:    "rejected",
			Summary:    reason,
		})
	}
	_, _ = b.audit.Append(actorID, "approver", "handoff_delivery_rejected", del.ID, map[string]any{"handoff_id": del.HandoffID, "reason": reason})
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
		m, depCfg, _ := b.findDepConfig(it.target, env.Source.BayID, env.Event)
		mode := depCfg.EffectiveMode(env.Event)
		// P1.14: Preserve dependency mode & mappings across pause/resume!
		switch mode {
		case "notify":
			_, _ = db.Exec(`UPDATE handoff_deliveries SET status = 'notified', mode = 'notify' WHERE id = ?`, it.id)
			if ch, ok := cordis.Use[chseam.Registry](b.ctx, chseam.ServiceKey); ok {
				ch.Notify(notifyTargetsForBay(m.Notifications, "on_release"), chseam.Notification{
					Event:   "handoff_notify",
					BayID:   it.target,
					Summary: fmt.Sprintf("Notified %s of resumed %s handoff %s from %s", it.target, env.Event, env.HandoffID, env.Source.BayID),
				})
			}
			drained++
		case "approve":
			del := hoseam.Delivery{ID: it.id, HandoffID: env.HandoffID, TargetBayID: it.target, Mode: "approve", Status: "pending_approval"}
			b.createDeliveryApproval(&del, *env, m)
			_, _ = db.Exec(`UPDATE handoff_deliveries SET status = 'pending_approval', mode = 'approve', approval_id = ? WHERE id = ?`, del.ApprovalID, it.id)
			drained++
		default:
			if env.Event != "withdraw" {
				if stale := b.setConsumerLatestSeq(it.target, env.Source.BayID, env.HandoffID, env.Source.Epoch, env.Source.Sequence, ""); stale {
					_, _ = db.Exec(`UPDATE handoff_deliveries SET status = 'stale_ignored', mode = 'auto' WHERE id = ?`, it.id)
					continue
				}
			}
			if env.Event != "withdraw" && m.DepsSync != nil && m.DepsSync.Strategy == "all" {
				ready, sibs := b.checkConsumerSync(it.target, m, *env)
				if !ready {
					_, _ = db.Exec(`UPDATE handoff_deliveries SET status = 'waiting_sync', mode = 'auto' WHERE id = ?`, it.id)
					continue
				}
				runID, err := b.dispatchDependentRun(it.target, m, depCfg, *env, sibs)
				if err == nil {
					_, _ = db.Exec(`UPDATE handoff_deliveries SET status = 'delivered', mode = 'auto', run_id = ? WHERE id = ?`, runID, it.id)
					b.markWaitingSyncReleased(it.target, runID)
					drained++
				}
				continue
			}
			runID, err := b.dispatchDependentRun(it.target, m, depCfg, *env, nil)
			if err == nil {
				_, _ = db.Exec(`UPDATE handoff_deliveries SET status = 'delivered', mode = 'auto', run_id = ? WHERE id = ?`, runID, it.id)
				drained++
			}
		}
	}
	return drained, nil
}

func (b *bus) Replay(handoffID string) ([]hoseam.Delivery, error) {
	env, err := b.Get(handoffID)
	if err != nil || env == nil {
		return nil, fmt.Errorf("handoff %q not found", handoffID)
	}
	dels, err := b.ingest(*env, env.Source.External, true, false)
	if err == nil {
		_, _ = b.audit.Append("svc_handoff", "service", "handoff_replayed", handoffID, map[string]any{
			"delivery_count": len(dels),
		})
	}
	return dels, err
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
	rows, err := db.Query(`SELECT id, handoff_id, target_bay_id, mode, status, run_id, approval_id, tainted, created_at FROM handoff_deliveries WHERE handoff_id = ? ORDER BY rowid ASC`, handoffID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []hoseam.Delivery
	for rows.Next() {
		var d hoseam.Delivery
		var ti int
		if rows.Scan(&d.ID, &d.HandoffID, &d.TargetBayID, &d.Mode, &d.Status, &d.RunID, &d.ApprovalID, &ti, &d.CreatedAt) == nil {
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

// LatestForConsumer returns the latest handoff accepted specifically by consumerBayID from providerBayID (P1.16).
func (b *bus) LatestForConsumer(consumerBayID, providerBayID string) (*hoseam.Envelope, error) {
	db, err := b.store.DB()
	if err != nil {
		return nil, err
	}
	var hid string
	err = db.QueryRow(`SELECT handoff_id FROM consumer_latest_handoffs WHERE consumer_bay_id = ? AND provider_bay_id = ?`, consumerBayID, providerBayID).Scan(&hid)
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

	now := time.Now().UTC().Format(time.RFC3339)

	// Item 08: Evict or restore global latest_handoffs rows pointing to the withdrawn handoff.
	var globalProviders []string
	if rows, qErr := db.Query(`SELECT provider_bay_id FROM latest_handoffs WHERE handoff_id = ?`, handoffID); qErr == nil {
		for rows.Next() {
			var pb string
			if rows.Scan(&pb) == nil {
				globalProviders = append(globalProviders, pb)
			}
		}
		_ = rows.Close()
	}
	for _, pb := range globalProviders {
		var prevID string
		err := db.QueryRow(`SELECT e.handoff_id FROM handoff_envelopes e
			WHERE e.source_bay_id = ? AND e.handoff_id != ? AND e.withdrawn = 0 AND e.event IN ('release', 'deploy')
			  AND (
			    EXISTS (SELECT 1 FROM handoff_deliveries d WHERE d.handoff_id = e.handoff_id AND d.status IN ('delivered', 'waiting_sync'))
			    OR NOT EXISTS (SELECT 1 FROM handoff_deliveries d WHERE d.handoff_id = e.handoff_id)
			  )
			ORDER BY e.rowid DESC LIMIT 1`, pb, handoffID).Scan(&prevID)
		if err == nil && prevID != "" {
			_, _ = db.Exec(`UPDATE latest_handoffs SET handoff_id = ?, updated_at = ? WHERE provider_bay_id = ?`, prevID, now, pb)
		} else {
			_, _ = db.Exec(`DELETE FROM latest_handoffs WHERE provider_bay_id = ?`, pb)
		}
	}

	// Item 08: Evict or restore per-consumer latest rows pointing to the withdrawn handoff.
	type consumerPair struct{ consumer, provider string }
	var pairs []consumerPair
	if rows, qErr := db.Query(`SELECT consumer_bay_id, provider_bay_id FROM consumer_latest_handoffs WHERE handoff_id = ?`, handoffID); qErr == nil {
		for rows.Next() {
			var cp consumerPair
			if rows.Scan(&cp.consumer, &cp.provider) == nil {
				pairs = append(pairs, cp)
			}
		}
		_ = rows.Close()
	}
	for _, cp := range pairs {
		var prevID string
		err := db.QueryRow(`SELECT d.handoff_id FROM handoff_deliveries d
			JOIN handoff_envelopes e ON e.handoff_id = d.handoff_id
			WHERE d.target_bay_id = ? AND e.source_bay_id = ? AND d.handoff_id != ?
			  AND e.withdrawn = 0 AND e.event IN ('release', 'deploy')
			  AND d.status IN ('delivered', 'waiting_sync')
			ORDER BY e.rowid DESC LIMIT 1`, cp.consumer, cp.provider, handoffID).Scan(&prevID)
		if err == nil && prevID != "" {
			_, _ = db.Exec(`UPDATE consumer_latest_handoffs SET handoff_id = ?, updated_at = ? WHERE consumer_bay_id = ? AND provider_bay_id = ?`,
				prevID, now, cp.consumer, cp.provider)
		} else {
			_, _ = db.Exec(`DELETE FROM consumer_latest_handoffs WHERE consumer_bay_id = ? AND provider_bay_id = ?`,
				cp.consumer, cp.provider)
		}
	}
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

func (b *bus) setConsumerLatest(consumerBayID, providerBayID, handoffID string) {
	b.setConsumerLatestSeq(consumerBayID, providerBayID, handoffID, 0, 0, "")
}

// setConsumerLatestSeq updates consumer_latest_handoffs for release/deploy only when (epoch, sequence)
// is not older than the currently accepted entry. Returns true if the incoming envelope was stale.
func (b *bus) setConsumerLatestSeq(consumerBayID, providerBayID, handoffID string, epoch int, seq int64, approvalID string) bool {
	db, err := b.store.DB()
	if err != nil {
		return false
	}
	if epoch > 0 || seq > 0 {
		var curEpoch int
		var curSeq int64
		var curID string
		if qErr := db.QueryRow(`SELECT handoff_id, last_accepted_epoch, last_accepted_sequence FROM consumer_latest_handoffs WHERE consumer_bay_id = ? AND provider_bay_id = ?`,
			consumerBayID, providerBayID).Scan(&curID, &curEpoch, &curSeq); qErr == nil && curID != "" && curID != handoffID {
			if curEpoch > 0 || curSeq > 0 {
				if epoch < curEpoch || (epoch == curEpoch && seq < curSeq) {
					return true
				}
			}
		}
	}
	_, _ = db.Exec(`INSERT INTO consumer_latest_handoffs (consumer_bay_id, provider_bay_id, handoff_id, last_accepted_epoch, last_accepted_sequence, approval_id, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(consumer_bay_id, provider_bay_id) DO UPDATE SET handoff_id=excluded.handoff_id, last_accepted_epoch=excluded.last_accepted_epoch, last_accepted_sequence=excluded.last_accepted_sequence, approval_id=excluded.approval_id, updated_at=excluded.updated_at`,
		consumerBayID, providerBayID, handoffID, epoch, seq, approvalID, time.Now().UTC().Format(time.RFC3339))
	return false
}

func isHexString(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return len(s) > 0
}

func (b *bus) insertDelivery(d hoseam.Delivery) {
	if db, err := b.store.DB(); err == nil {
		ti := 0
		if d.Tainted {
			ti = 1
		}
		_, _ = db.Exec(`INSERT INTO handoff_deliveries (id, handoff_id, target_bay_id, mode, status, run_id, approval_id, tainted, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			d.ID, d.HandoffID, d.TargetBayID, d.Mode, d.Status, d.RunID, d.ApprovalID, ti, d.CreatedAt)
	}
}

func (b *bus) markWaitingSyncReleased(consumerBayID, runID string) {
	if db, err := b.store.DB(); err == nil {
		_, _ = db.Exec(`UPDATE handoff_deliveries SET status = 'delivered', run_id = ? WHERE target_bay_id = ? AND status = 'waiting_sync'`,
			runID, consumerBayID)
	}
}

func (b *bus) checkConsumerSync(consumerBayID string, m mseam.Manifest, triggerEnv hoseam.Envelope) (bool, map[string]*hoseam.Envelope) {
	waitSet := map[string]bool{}
	if m.DepsSync != nil {
		for _, a := range m.DepsSync.WaitFor {
			waitSet[a] = true
		}
	}
	var maxAge time.Duration
	if m.DepsSync != nil && strings.TrimSpace(m.DepsSync.Window) != "" {
		if d, err := time.ParseDuration(strings.TrimSpace(m.DepsSync.Window)); err == nil && d > 0 {
			maxAge = d
		}
	}
	refTime := time.Now().UTC()
	if ts, err := time.Parse(time.RFC3339, triggerEnv.Source.EmittedAt); err == nil {
		refTime = ts
	}

	sibs := make(map[string]*hoseam.Envelope, len(m.Deps))
	for _, d := range m.Deps {
		key := d.Bay
		if key == "" {
			key = d.Alias
		}
		if key == "" {
			continue
		}
		isRequired := d.Required == nil || *d.Required
		if len(waitSet) > 0 {
			isRequired = waitSet[d.Alias] || waitSet[d.Bay]
		}
		// SPEC-03: Notify-only deps never satisfy the all-sync barrier.
		if d.EffectiveMode(triggerEnv.Event) == "notify" {
			if isRequired {
				return false, nil
			}
			continue
		}
		var env *hoseam.Envelope
		if key == triggerEnv.Source.BayID {
			cp := triggerEnv
			env = &cp
		} else {
			env, _ = b.LatestForConsumer(consumerBayID, key)
		}
		if env == nil || b.IsWithdrawn(env.HandoffID) {
			if isRequired {
				return false, nil
			}
			continue
		}
		if maxAge > 0 {
			if ts, err := time.Parse(time.RFC3339, env.Source.EmittedAt); err == nil && refTime.Sub(ts) > maxAge {
				if isRequired {
					return false, nil
				}
				continue
			}
		}
		sibs[key] = env
	}
	return true, sibs
}

func (b *bus) collectFreshSiblings(consumerBayID string, m mseam.Manifest, triggerEnv hoseam.Envelope) map[string]*hoseam.Envelope {
	sibs := make(map[string]*hoseam.Envelope, len(m.Deps))
	for _, d := range m.Deps {
		if d.Bay == "" {
			continue
		}
		if d.Bay == triggerEnv.Source.BayID {
			cp := triggerEnv
			sibs[d.Bay] = &cp
			continue
		}
		if env, _ := b.LatestForConsumer(consumerBayID, d.Bay); env != nil && !b.IsWithdrawn(env.HandoffID) {
			sibs[d.Bay] = env
		}
	}
	return sibs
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

func normalizeEnvelopeTriggerType(raw string) string {
	switch raw {
	case "cli", "git", "webhook", "cron", "slack", "discord", "telegram", "bay-handoff", "remote", "external-watch", "tracker":
		return raw
	case "handoff":
		return "bay-handoff"
	default:
		return "cli"
	}
}
