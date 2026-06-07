package pomerene

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"
)

// WithCacheOptions configures WithCache. ExtractGoal and ToOutput are required;
// the rest are optional.
type WithCacheOptions[I any, O any] struct {
	Cache *Client

	// ExtractGoal returns the goal string the cache clusters on.
	ExtractGoal func(I) string
	// ExtractContext returns the per-call context that gates a hit. Optional.
	ExtractContext func(I) map[string]any
	// ToOutput rebuilds the agent's output from a cached trajectory (usually
	// by reading/unmarshalling trajectory.Outcome).
	ToOutput func(*TrajectoryEntry, I) (O, error)

	// AbstractGoal, if set, enables the R10 cascade (the returned string is the
	// abstract goal for the input). Optional.
	AbstractGoal func(I) string

	// PartialReplay controls L2 handling: "fallthrough" (default — run the live
	// agent on an L2 hit) or "cached" (use the cached trajectory).
	PartialReplay string

	// DisableRecord turns off auto-storing trajectories on a miss. Recording is
	// on by default (zero value records).
	DisableRecord bool
}

// WithCache wraps an agent so cache hits are served deterministically and misses
// fall through to the live agent (then get recorded). The wrapped function has
// the same signature as the agent.
//
//	cached := pomerene.WithCache(myAgent, pomerene.WithCacheOptions[Input, string]{
//	    Cache:          client,
//	    ExtractGoal:    func(in Input) string { return in.Question },
//	    ExtractContext: func(in Input) map[string]any { return map[string]any{"userId": in.UserID} },
//	    ToOutput:       func(t *pomerene.TrajectoryEntry, _ Input) (string, error) { return t.Outcome, nil },
//	})
func WithCache[I any, O any](agent func(context.Context, I) (O, error), opts WithCacheOptions[I, O]) func(context.Context, I) (O, error) {
	return func(ctx context.Context, input I) (O, error) {
		goal := opts.ExtractGoal(input)
		var contextMap map[string]any
		if opts.ExtractContext != nil {
			contextMap = opts.ExtractContext(input)
		}

		var (
			result ReplayResult
			err    error
		)
		if opts.AbstractGoal != nil {
			result, err = opts.Cache.LookupWithFallback(ctx, goal, contextMap, opts.AbstractGoal(input))
		} else {
			result, err = opts.Cache.Lookup(ctx, goal, contextMap)
		}
		if err != nil {
			var zero O
			return zero, err
		}

		if result.Level == "L1" && result.Trajectory != nil {
			return opts.ToOutput(result.Trajectory, input)
		}
		if result.Level == "L2" && result.Trajectory != nil && opts.PartialReplay == "cached" {
			return opts.ToOutput(result.Trajectory, input)
		}

		// Miss (or L2 fallthrough) — run the live agent.
		output, err := agent(ctx, input)
		if err != nil {
			return output, err
		}

		if !opts.DisableRecord {
			entry := buildAutoEntry(goal, output)
			// Best-effort: a failed write must not break the agent.
			_ = opts.Cache.StoreWithContext(ctx, entry, contextMap)
		}
		return output, nil
	}
}

func buildAutoEntry[O any](goal string, output O) StorableEntry {
	return StorableEntry{
		ID:              "auto-" + randID(),
		Goal:            goal,
		GoalEmbedding:   []float64{}, // server embeds
		ContextSnapshot: nil,         // server classifies from raw context
		Steps: []TrajectoryStep{
			{Type: "tool_call", Tool: "agent", Output: output, Tokens: 0},
		},
		TaintMap:  []TaintRecord{},
		Outcome:   toOutcomeString(output),
		Cost:      TokenCost{},
		Timestamp: time.Now().UTC(),
		Metadata:  map[string]any{"auto": true},
	}
}

func toOutcomeString[O any](output O) string {
	if s, ok := any(output).(string); ok {
		return s
	}
	b, err := json.Marshal(output)
	if err != nil {
		return fmt.Sprintf("%v", output)
	}
	return string(b)
}

func randID() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return fmt.Sprintf("%d-%s", time.Now().UnixNano(), hex.EncodeToString(b))
}
