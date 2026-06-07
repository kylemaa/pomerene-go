// Package pomerene is the official Go client for the Pomerene Cloud API
// (https://api.pomerene.io) — a deterministic trajectory cache for agentic
// systems. The cache layer runs no LLM on the hit path; on a miss your live
// agent runs and you store the resulting trajectory for next time.
//
// Types mirror packages/cloud/openapi.yaml. See README.md for usage.
package pomerene

import "time"

// TokenCost is the per-trajectory token/cost breakdown.
type TokenCost struct {
	PromptTokens     int     `json:"promptTokens"`
	CompletionTokens int     `json:"completionTokens"`
	TotalTokens      int     `json:"totalTokens"`
	EstimatedUsd     float64 `json:"estimatedUsd"`
}

// TrajectoryStep is one recorded step of an agent run.
type TrajectoryStep struct {
	Type       string `json:"type"` // tool_call | reasoning | observation
	Tool       string `json:"tool,omitempty"`
	Input      any    `json:"input,omitempty"`
	Output     any    `json:"output,omitempty"`
	Tokens     int    `json:"tokens"`
	SideEffect string `json:"sideEffect,omitempty"` // read | replay_safe_write | external_write
}

// ContextField is one classified context field. Value's concrete type varies
// by Category (the server classifies raw context into these).
type ContextField struct {
	Category  string    `json:"category"` // ephemeral | structural | semantic | discrete
	Key       string    `json:"key"`
	Value     any       `json:"value"`
	Embedding []float64 `json:"embedding,omitempty"`
}

// TaintRecord records which context fields a step read (drives L2 partial replay).
type TaintRecord struct {
	StepIndex  int      `json:"stepIndex"`
	FieldsRead []string `json:"fieldsRead"`
}

// TrajectoryEntry is a full cached trajectory as returned in a hit.
type TrajectoryEntry struct {
	ID                    string            `json:"id"`
	TenantID              string            `json:"tenantId,omitempty"`
	Goal                  string            `json:"goal"`
	GoalHash              string            `json:"goalHash,omitempty"`
	ContextHash           string            `json:"contextHash,omitempty"`
	GoalEmbedding         []float64         `json:"goalEmbedding"`
	ContextSnapshot       []ContextField    `json:"contextSnapshot"`
	Steps                 []TrajectoryStep  `json:"steps"`
	TaintMap              []TaintRecord     `json:"taintMap"`
	Outcome               string            `json:"outcome"`
	Cost                  TokenCost         `json:"cost"`
	ReplayAccuracy        *float64          `json:"replayAccuracy"`
	Timestamp             time.Time         `json:"timestamp"`
	Metadata              map[string]any    `json:"metadata"`
	AbstractGoal          string            `json:"abstractGoal,omitempty"`
	AbstractGoalEmbedding []float64         `json:"abstractGoalEmbedding,omitempty"`
	GoalSlots             map[string]string `json:"goalSlots,omitempty"`
}

// StorableEntry is the payload for Store. It equals TrajectoryEntry minus the
// server-derived hashes. GoalEmbedding may be empty — the server will embed
// the goal. ContextSnapshot may be empty if you pass raw context to Store
// (the server classifies it).
type StorableEntry struct {
	ID              string            `json:"id"`
	TenantID        string            `json:"tenantId,omitempty"`
	Goal            string            `json:"goal"`
	GoalEmbedding   []float64         `json:"goalEmbedding"`
	ContextSnapshot []ContextField    `json:"contextSnapshot,omitempty"`
	Steps           []TrajectoryStep  `json:"steps"`
	TaintMap        []TaintRecord     `json:"taintMap"`
	Outcome         string            `json:"outcome"`
	Cost            TokenCost         `json:"cost"`
	ReplayAccuracy  *float64          `json:"replayAccuracy"`
	Timestamp       time.Time         `json:"timestamp"`
	Metadata        map[string]any    `json:"metadata"`
	AbstractGoal    string            `json:"abstractGoal,omitempty"`
	GoalSlots       map[string]string `json:"goalSlots,omitempty"`
}

// ReplayResult is the outcome of a Lookup: an L1/L2 hit (with a Trajectory) or
// a miss (Trajectory nil).
type ReplayResult struct {
	Level         string           `json:"level"` // L1 | L2 | miss
	Via           string           `json:"via,omitempty"`
	Trajectory    *TrajectoryEntry `json:"trajectory"`
	StepsReplayed int              `json:"stepsReplayed,omitempty"`
	StepsSkipped  int              `json:"stepsSkipped,omitempty"`
	LatencyMs     float64          `json:"latencyMs"`
}

// Hit reports whether the lookup returned a usable cached trajectory.
func (r ReplayResult) Hit() bool { return r.Level == "L1" || r.Level == "L2" }

// Miss reports whether the lookup missed.
func (r ReplayResult) Miss() bool { return r.Level == "miss" }

// UsageRow is this tenant's month-to-date counters.
type UsageRow struct {
	TenantID       string `json:"tenantId"`
	YearMonth      string `json:"yearMonth"`
	LookupCount    int    `json:"lookupCount"`
	StoreCount     int    `json:"storeCount"`
	EmbeddingCount int    `json:"embeddingCount"`
}

// Stats is the response from Stats.
type Stats struct {
	TenantID string   `json:"tenantId"`
	Plan     string   `json:"plan"`
	Usage    UsageRow `json:"usage"`
	Limits   struct {
		Lookups    int `json:"lookups"`
		Embeddings int `json:"embeddings"`
	} `json:"limits"`
	Last24h struct {
		Lookups      int     `json:"lookups"`
		L1           int     `json:"l1"`
		L2           int     `json:"l2"`
		Miss         int     `json:"miss"`
		HitRate      float64 `json:"hitRate"`
		CostSavedUsd float64 `json:"costSavedUsd"`
	} `json:"last24h"`
}
