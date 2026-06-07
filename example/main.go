// Minimal example: wrap a trivial agent with Pomerene and run it.
//
//	export POMERENE_API_KEY=atc_live_...
//	go run ./example
package main

import (
	"context"
	"fmt"
	"os"

	"github.com/kylemaa/pomerene-go/pomerene"
)

type Query struct {
	Question string
	UserID   string
}

func main() {
	key := os.Getenv("POMERENE_API_KEY")
	if key == "" {
		fmt.Println("set POMERENE_API_KEY")
		os.Exit(1)
	}

	client, err := pomerene.New(key) // defaults to https://api.pomerene.io
	if err != nil {
		panic(err)
	}

	// Your existing agent — anything func(ctx, I) (O, error).
	agent := func(_ context.Context, q Query) (string, error) {
		// ... your real LLM call here ...
		return "Reset it from Settings → Security → Reset password.", nil
	}

	cached := pomerene.WithCache(agent, pomerene.WithCacheOptions[Query, string]{
		Cache:          client,
		ExtractGoal:    func(q Query) string { return q.Question },
		ExtractContext: func(q Query) map[string]any { return map[string]any{"userId": q.UserID} },
		ToOutput:       func(t *pomerene.TrajectoryEntry, _ Query) (string, error) { return t.Outcome, nil },
	})

	ctx := context.Background()
	ans, err := cached(ctx, Query{Question: "How do I reset my password?", UserID: "u1"})
	if err != nil {
		panic(err)
	}
	fmt.Println("answer:", ans)

	stats, err := client.Stats(ctx)
	if err == nil {
		fmt.Printf("usage this month: %d lookups / %d limit\n", stats.Usage.LookupCount, stats.Limits.Lookups)
	}
}
