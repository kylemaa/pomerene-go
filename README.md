# Pomerene Go client

Official Go client for the [Pomerene](https://pomerene.io) Cloud API — a deterministic trajectory cache for agentic systems. No LLM runs on the cache hit path; on a miss your live agent runs and the trajectory is recorded for next time.

> This repo is the public, standalone mirror of the Go client. The cache engine is closed-source and runs server-side at `api.pomerene.io`; this client is a thin, dependency-free HTTP wrapper (stdlib only).

## Install

```bash
go get github.com/kylemaa/pomerene-go/pomerene
```

## Quick start

```go
import "github.com/kylemaa/pomerene-go/pomerene"

client, _ := pomerene.New("atc_live_…") // defaults to https://api.pomerene.io

cached := pomerene.WithCache(myAgent, pomerene.WithCacheOptions[Query, string]{
    Cache:          client,
    ExtractGoal:    func(q Query) string { return q.Question },           // what clusters as "the same task"
    ExtractContext: func(q Query) map[string]any { return map[string]any{"userId": q.UserID} }, // what gates a hit
    ToOutput:       func(t *pomerene.TrajectoryEntry, _ Query) (string, error) { return t.Outcome, nil },
})

out, err := cached(ctx, Query{Question: "How do I reset my password?", UserID: "u1"})
```

Call `cached` exactly like your original agent. First time a task is seen → your agent runs and the result is recorded. A later semantically similar task → instant cached answer, no LLM call.

## Direct API

```go
res, _ := client.Lookup(ctx, goal, map[string]any{"userId": "u1"})
if res.Hit() { use(res.Trajectory.Outcome) }

// Record a trajectory; pass raw context and the server classifies it:
client.StoreWithContext(ctx, entry, map[string]any{"userId": "u1"})

stats, _ := client.Stats(ctx) // usage + quota
```

## Managed abstraction (no LLM key needed)

Pomerene's R10 cascade normally needs an abstract form of the goal, which you'd compute with your own LLM and pass via `LookupWithFallback(ctx, goal, ctx, abstractGoal)`.

If your API key has **managed abstraction** enabled, you don't need any of that — and you need **no LLM key for Pomerene**. The cloud abstracts your goals on its own key: at write time, and lazily at lookup time (only after the exact/semantic path misses, so cache hits stay LLM-free). Just use `WithCache` / `Lookup` normally with no `AbstractGoal`:

```go
// Managed-abstraction key → the server handles R10. Nothing extra to do.
cached := pomerene.WithCache(myAgent, pomerene.WithCacheOptions[Query, string]{
    Cache:       client,
    ExtractGoal: func(q Query) string { return q.Question },
    ToOutput:    func(t *pomerene.TrajectoryEntry, _ Query) (string, error) { return t.Outcome, nil },
})
```

Ask your Pomerene contact to enable managed abstraction on your key. (If you'd rather run abstraction yourself, set `WithCacheOptions.AbstractGoal` and the client sends it — no managed call happens.)

## Resilience (defaults)

- **Lookup fails open** — on transport failure returns a synthetic miss (your agent runs live; a cloud outage can't break it). Toggle with `WithLookupFailOpen(false)`.
- **Store fails closed** — a dropped write surfaces as an error. Toggle with `WithStoreFailOpen(true)`.
- **Retries** — 3 attempts with backoff (100ms/500ms/2s) on 5xx/408/429/network. `WithMaxRetries(n)`.
- **Circuit breaker** — opens for 30s after 5 consecutive failures. `ResetCircuit()`.

Options: `WithEndpoint`, `WithHTTPClient`, `WithMaxRetries`, `WithLookupFailOpen`, `WithStoreFailOpen`.

## Test

```bash
go test ./...      # runs against an in-process mock server
go run ./example   # needs POMERENE_API_KEY
```

## License

MIT
