// Package ingest converts raw source payloads into Invocations and persists them.
package ingest

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/scbrown/desire-path/internal/analyze"
	"github.com/scbrown/desire-path/internal/model"
	"github.com/scbrown/desire-path/internal/quipufailure"
	"github.com/scbrown/desire-path/internal/redact"
	"github.com/scbrown/desire-path/internal/source"
	"github.com/scbrown/desire-path/internal/store"
	"github.com/scbrown/desire-path/internal/transcript"
)

// Ingest parses raw bytes using the named source plugin, converts the
// extracted fields into an Invocation, and persists it via the store.
//
// The source plugin must be registered in the source registry. If the
// source name is unknown, Ingest returns an error.
//
// ToolName is required; if the source plugin returns empty ToolName,
// Ingest returns an error. UUID and timestamp are auto-generated if
// not already set.
func Ingest(ctx context.Context, s store.Store, raw []byte, sourceName string) (model.Invocation, error) {
	src := source.Get(sourceName)
	if src == nil {
		return model.Invocation{}, fmt.Errorf("unknown source: %q", sourceName)
	}

	fields, err := src.Extract(raw)
	if err != nil {
		return model.Invocation{}, fmt.Errorf("extracting fields: %w", err)
	}

	return IngestFields(ctx, s, fields, sourceName)
}

// IngestFields converts pre-extracted Fields into an Invocation and persists
// it via the store. When the invocation is an error, a Desire is also written
// so failures appear in both reporting views (dp list/paths/stats for desires,
// dp export --type invocations for the full picture).
//
// When transcript_path and tool_use_id are available in Fields.Extra, the
// transcript is parsed to enrich the invocation with turn context (turn_id,
// turn_sequence, turn_length).
//
// This runs once per tool call, so it must never read the whole store:
// history-wide analysis such as analyze.SurfaceTurnPatternDesires stays out.
func IngestFields(ctx context.Context, s store.Store, fields *source.Fields, sourceName string) (model.Invocation, error) {
	return IngestFieldsWithNoStore(ctx, s, fields, sourceName, currentNoStore())
}

// IngestFieldsWithNoStore applies the caller's policy snapshot to this call
// without changing the process-wide no-store rule.
func IngestFieldsWithNoStore(ctx context.Context, s store.Store, fields *source.Fields, sourceName string, rule redact.NoStore) (model.Invocation, error) {
	return ingestFields(ctx, s, fields, sourceName, rule, currentCompanionPolicy())
}

const companionLink = "review_of"

// Use one snapshot for both the proof and preparation of any linked rows.
type companionPolicy struct {
	enabled, hosts, server, agent string
}

func currentCompanionPolicy() companionPolicy {
	return companionPolicy{os.Getenv("DP_QUIPU_REVIEW"), os.Getenv("DP_QUIPU_HTTP_HOSTS"), os.Getenv("QUIPU_SERVER"), os.Getenv("DP_AGENT")}
}

func (p companionPolicy) fingerprint() ([sha256.Size]byte, error) {
	encoded, err := json.Marshal([]string{p.enabled, p.hosts, p.server, p.agent})
	if err != nil {
		return [sha256.Size]byte{}, fmt.Errorf("encoding companion policy: %w", err)
	}
	return sha256.Sum256(encoded), nil
}

func ingestFields(ctx context.Context, s store.Store, fields *source.Fields, sourceName string, rule redact.NoStore, policy companionPolicy) (model.Invocation, error) {
	if fields.Category != "" && !model.ValidDesireCategory(fields.Category) {
		return model.Invocation{}, fmt.Errorf("%w: unknown desire category: %q", ErrInvalidCall, fields.Category)
	}
	if fields.Category == model.CategoryRejectedCall && strings.TrimSpace(fields.Error) == "" {
		return model.Invocation{}, fmt.Errorf("%w: rejected-call requires a rejection reason in error", ErrInvalidCall)
	}
	fields = withholdText(fields, sourceName, rule)
	fields = bashEvidence(fields)
	_, remote := s.(*store.RemoteStore)
	fields = readEvidence(fields, !remote)
	fields, idioms := argumentEvidence(fields)
	fields = redactStored(fields)
	var reviewFields *source.Fields
	if policy.enabled == "1" {
		hosts := strings.Split(policy.hosts, ",")
		if server, err := url.Parse(policy.server); err == nil && server.Hostname() != "" {
			hosts = append(hosts, server.Hostname())
		}
		if sanitized, recognized := quipufailure.Prepare(fields, hosts, policy.agent); recognized {
			reviewFields = sanitized
		}
	}
	inv, err := toInvocation(fields, sourceName)
	if err != nil {
		return model.Invocation{}, fmt.Errorf("%w: %w", ErrInvalidCall, err)
	}
	identify(ctx, "", &inv.ID)
	if c, ok := ctx.Value(callKey{}).(call); ok {
		inv.Timestamp = c.at
	}

	turns := enrichTurnContext(s, &inv, fields)

	if err := stored(ctx, s.RecordInvocation(ctx, inv)); err != nil {
		return model.Invocation{}, fmt.Errorf("storing invocation: %w", err)
	}
	if fn, ok := ctx.Value(invocationStoredKey{}).(func()); ok {
		fn()
	}
	turns.settle(ctx, s, inv.ID)

	// Detect recovery: successful invocation for a tool that previously failed
	if !inv.IsError && fields.Category == "" && len(idioms) == 0 {
		rec := inv
		rec.ToolInput = fields.ToolInput        // same input a failed call's desire keeps
		_ = s.DetectAndRecordRecovery(ctx, rec) // best-effort
	}

	if inv.IsError || fields.Category != "" || len(idioms) > 0 {
		d := toDesire(fields, sourceName, inv.Timestamp, inv.Metadata)
		if len(idioms) > 0 && !inv.IsError && fields.Category == "" {
			d.Category = model.CategoryArgumentDesire
			if d.Error == "" {
				d.Error = "idiom expectation observed on successful call; semantic outcome unverified"
			}
		}
		identify(ctx, "desire", &d.ID)
		if err := stored(ctx, s.RecordDesire(ctx, d)); err != nil {
			return model.Invocation{}, fmt.Errorf("storing desire: %w", err)
		}
	}

	// Opt-in review is additive. Never replace the established source tool name,
	// session, CWD, turn enrichment, or legacy recovery/desire behavior. Only the
	// companion record is normalized/redacted and excluded from legacy matching.
	if reviewFields != nil {
		reviewFields.Extra[companionLink], _ = json.Marshal(inv.ID)
		// Legacy recovery lookup is tool-only, so companions need a distinct namespace.
		reviewFields.ToolName = "quipu-review:" + reviewFields.ToolName
		review, err := toInvocation(reviewFields, "quipu-review")
		if err != nil {
			return inv, fmt.Errorf("preparing Quipu review (ordinary invocation recorded): %w", err)
		}
		identify(ctx, "review", &review.ID)
		review.Timestamp = inv.Timestamp
		if err := stored(ctx, s.RecordInvocation(ctx, review)); err != nil {
			return inv, fmt.Errorf("appending Quipu review (ordinary invocation recorded): %w", err)
		}
		if review.IsError {
			d := toDesire(reviewFields, "quipu-review", review.Timestamp, review.Metadata)
			identify(ctx, "review-desire", &d.ID)
			if err := stored(ctx, s.RecordDesire(ctx, d)); err != nil {
				return inv, fmt.Errorf("appending Quipu review desire (invocations recorded): %w", err)
			}
		}
	}

	return inv, nil
}

// ErrInvalidCall marks a call that can never be stored, however the store is.
var ErrInvalidCall = errors.New("invalid call")

type callKey struct{}

type call struct {
	id     uuid.UUID
	at     time.Time
	replay bool
}

// WithCall returns a context that makes IngestFields store a call that was put
// down earlier: with the ID and the time it got then. Storing the same call
// again changes nothing, so a run that was cut off can be repeated.
func WithCall(ctx context.Context, id string, at time.Time) context.Context {
	parsed, err := uuid.Parse(id)
	if err != nil {
		parsed = uuid.NewSHA1(uuid.Nil, []byte(id))
	}
	return context.WithValue(ctx, callKey{}, call{id: parsed, at: at, replay: true})
}

// WithUniqueCall assigns stable row IDs but treats a repeat as a failed write.
// This prevents a previous invocation from satisfying a new receipt request.
func WithUniqueCall(ctx context.Context, key string, at time.Time) context.Context {
	return context.WithValue(ctx, callKey{}, call{id: uuid.NewSHA1(uuid.Nil, []byte(key)), at: at})
}

// identify gives one row of a call its ID. part names the row within the call.
// Without WithCall the new ID that the row has stays.
func identify(ctx context.Context, part string, id *string) {
	if c, ok := ctx.Value(callKey{}).(call); ok {
		*id = c.id.String()
		if part != "" {
			*id = uuid.NewSHA1(c.id, []byte(part)).String()
		}
	}
}

// stored takes a row that is there already for stored, if the call is one that
// may be repeated.
func stored(ctx context.Context, err error) error {
	if c, ok := ctx.Value(callKey{}).(call); ok && c.replay && store.IsDuplicateID(err) {
		return nil
	}
	return err
}

type invocationStoredKey struct{}

// OnInvocationStored returns a context that makes IngestFields call fn as soon
// as the invocation row is written, before the rest of the record. A caller
// that has to know this must not wrap the store instead: a wrapper hides what
// kind of store it is and what else it can do.
func OnInvocationStored(ctx context.Context, fn func()) context.Context {
	return context.WithValue(ctx, invocationStoredKey{}, fn)
}

// toDesire converts source.Fields into a model.Desire, reusing the timestamp
// and pre-marshaled metadata from the companion invocation for consistency.
// It also auto-categorizes the desire based on error patterns.
func toDesire(f *source.Fields, sourceName string, ts time.Time, metadata json.RawMessage) model.Desire {
	category := f.Category
	if category == "" {
		category = analyze.CategorizeDesire(f.ToolName, f.Error, f.ToolInput)
	}
	return model.Desire{
		ID:        uuid.New().String(),
		ToolName:  f.ToolName,
		ToolInput: f.ToolInput,
		Error:     f.Error,
		Category:  category,
		Source:    sourceName,
		SessionID: f.InstanceID,
		CWD:       f.CWD,
		Timestamp: ts,
		Metadata:  metadata,
	}
}

// toInvocation converts source.Fields into a model.Invocation, generating
// UUID and timestamp if needed, and marshaling Extra into Metadata.
func toInvocation(f *source.Fields, sourceName string) (model.Invocation, error) {
	if f.ToolName == "" {
		return model.Invocation{}, fmt.Errorf("missing required field: tool_name")
	}

	inv := model.Invocation{
		ID:         uuid.New().String(),
		Source:     sourceName,
		InstanceID: f.InstanceID,
		ToolName:   f.ToolName,
		IsError:    f.Error != "",
		Error:      f.Error,
		CWD:        f.CWD,
		Timestamp:  time.Now(),
	}

	if len(f.Extra) > 0 {
		meta, err := json.Marshal(f.Extra)
		if err != nil {
			return model.Invocation{}, fmt.Errorf("marshaling metadata: %w", err)
		}
		inv.Metadata = meta
	}

	return inv, nil
}

// turnFiller is a store that can add turn fields to a row it already holds.
type turnFiller interface {
	FillTurn(ctx context.Context, id, turnID string, sequence, length int) error
}

// turnContext is what one call learned from its transcript.
type turnContext struct {
	path, cursorDir, toolUseID string
	missing                    bool // this call is not in the transcript yet
	late                       []transcript.Pending
	found                      map[string]transcript.Position
}

// enrichTurnContext reads what is new in the transcript (if available) to populate turn
// fields on the invocation. It matches the current tool_use_id within the
// transcript to determine which turn this invocation belongs to.
//
// The agent may write a tool call to its transcript only after the hook has
// run. Such a row is stored without turn fields, and a later call in the
// session fills them in (see settle).
//
// If transcript_path or tool_use_id are missing from Fields.Extra, or if
// parsing fails, the invocation is left with zero-value turn fields (which
// is fine — turn data is best-effort enrichment).
func enrichTurnContext(s store.Store, inv *model.Invocation, fields *source.Fields) turnContext {
	t := turnContext{
		path:      extraString(fields.Extra, "transcript_path"),
		toolUseID: extraString(fields.Extra, "tool_use_id"),
	}
	if inv.Source == "codex" {
		// A Codex rollout is not a Claude transcript, and Codex names the turn
		// in the payload itself. Parsing the rollout here would only queue
		// pending lookups that can never resolve.
		if turn := extraString(fields.Extra, "turn_id"); turn != "" {
			inv.TurnID = inv.InstanceID + ":" + turn
		}
		return turnContext{}
	}
	// A child can run across parent turns. Mark it without inventing a
	// position or queuing a lookup in the parent transcript. Turn reports
	// include only positive lengths.
	if inv.Source == "claude-code" && strings.TrimSpace(extraString(fields.Extra, "agent_id")) != "" {
		inv.TurnID = "subagent"
		return turnContext{}
	}
	if t.path == "" || t.toolUseID == "" {
		return t
	}
	if cache, err := os.UserCacheDir(); err == nil {
		t.cursorDir = filepath.Join(cache, "desire-path", "transcripts")
	}
	ids := []string{t.toolUseID}
	_, canFill := s.(turnFiller)
	if canFill {
		t.late = transcript.LoadPending(t.path, t.cursorDir)
		for _, p := range t.late {
			ids = append(ids, p.ToolUseID)
		}
	}
	found, err := transcript.LocateAll(t.path, ids, t.cursorDir)
	if err != nil {
		return t // not readable: leave the turn fields empty
	}
	t.found = found
	pos, ok := found[t.toolUseID]
	if !ok {
		t.missing = canFill
		return t
	}
	inv.TurnID = turnID(pos)
	inv.TurnSequence = pos.Sequence
	inv.TurnLength = pos.Length
	return t
}

func turnID(pos transcript.Position) string {
	return fmt.Sprintf("%s:%d", pos.SessionID, pos.Turn)
}

// settle runs once the row is stored. It fills in earlier rows whose tool call
// has now appeared, and remembers this row if its own call has not. Best effort.
func (t turnContext) settle(ctx context.Context, s store.Store, row string) {
	filler, ok := s.(turnFiller)
	if !ok {
		return
	}
	for _, p := range t.late {
		pos, ok := t.found[p.ToolUseID]
		if ok && filler.FillTurn(ctx, p.Row, turnID(pos), pos.Sequence, pos.Length) == nil {
			transcript.DropPending(t.path, t.cursorDir, p)
		}
	}
	if t.missing {
		_ = transcript.SavePending(t.path, t.cursorDir, transcript.Pending{Row: row, ToolUseID: t.toolUseID})
	}
}

// extraString extracts a string value from the Extra map, unquoting the JSON.
func extraString(extra map[string]json.RawMessage, key string) string {
	raw, ok := extra[key]
	if !ok {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return ""
	}
	return s
}

// CompleteAgy reserves every possible row ID, including absent companions,
// so a stray partial write cannot be mistaken for a new delivery.
func CompleteAgy(ctx context.Context, path string, key, raw []byte, c store.AgyCompletion, fields *source.Fields, rule redact.NoStore) error {
	identify(ctx, "", &c.Invocation)
	identify(ctx, "desire", &c.Desire)
	identify(ctx, "review", &c.Companion)
	identify(ctx, "review-desire", &c.CompanionDesire)
	if c.Invocation == "" {
		return ErrInvalidCall
	}
	policy := currentCompanionPolicy()
	fingerprint, err := policy.fingerprint()
	if err != nil {
		return err
	}
	c.PolicyFingerprint = fingerprint
	c.CompanionLink = companionLink
	return c.CompleteAgy(ctx, path, key, raw, func(s store.Store) error {
		inv, err := ingestFields(ctx, s, fields, "agy", rule, policy)
		if err != nil {
			return err
		}
		if inv.ID != c.Invocation || inv.InstanceID != c.Session || inv.IsError != (c.Outcome == "failure") {
			return ErrInvalidCall
		}
		return nil
	})
}
