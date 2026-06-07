package pomerene

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func newTestClient(t *testing.T, endpoint string) *Client {
	t.Helper()
	c, err := New("atc_test_abc123", WithEndpoint(endpoint), WithMaxRetries(2))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return c
}

func TestNewRejectsBadKey(t *testing.T) {
	if _, err := New("not-a-key"); err == nil {
		t.Fatal("expected error for malformed key")
	}
	if _, err := New("atc_live_ok"); err != nil {
		t.Fatalf("unexpected error for valid key: %v", err)
	}
}

func TestLookupHit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/lookup" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer atc_test_abc123" {
			t.Errorf("missing bearer auth, got %q", got)
		}
		_ = json.NewEncoder(w).Encode(ReplayResult{
			Level:         "L1",
			Trajectory:    &TrajectoryEntry{ID: "t1", Goal: "g", Outcome: "the answer"},
			StepsReplayed: 1,
			LatencyMs:     12.5,
		})
	}))
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	res, err := c.Lookup(context.Background(), "g", map[string]any{"userId": "u1"})
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	if !res.Hit() || res.Trajectory == nil || res.Trajectory.Outcome != "the answer" {
		t.Fatalf("unexpected result: %+v", res)
	}
}

func TestLookupFailsOpenOnServerError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	res, err := c.Lookup(context.Background(), "g", nil)
	if err != nil {
		t.Fatalf("expected fail-open (nil err), got %v", err)
	}
	if !res.Miss() {
		t.Fatalf("expected synthetic miss, got %+v", res)
	}
}

func TestRetriesThenSucceeds(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) < 3 {
			http.Error(w, "transient", http.StatusServiceUnavailable)
			return
		}
		_ = json.NewEncoder(w).Encode(ReplayResult{Level: "miss"})
	}))
	defer srv.Close()

	c := newTestClient(t, srv.URL) // maxRetries=2 → up to 3 attempts
	if _, err := c.Lookup(context.Background(), "g", nil); err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	if got := atomic.LoadInt32(&calls); got != 3 {
		t.Fatalf("expected 3 attempts, got %d", got)
	}
}

func TestStoreFailsClosed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "bad", http.StatusBadRequest)
	}))
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	err := c.Store(context.Background(), StorableEntry{ID: "x", Goal: "g"})
	if err == nil {
		t.Fatal("expected error (store fails closed)")
	}
}

func TestStats(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"tenantId":"acme","plan":"free","usage":{"lookupCount":3},"limits":{"lookups":10000},"last24h":{"hitRate":0.5}}`))
	}))
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	s, err := c.Stats(context.Background())
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if s.TenantID != "acme" || s.Usage.LookupCount != 3 || s.Limits.Lookups != 10000 {
		t.Fatalf("unexpected stats: %+v", s)
	}
}

func TestWithCacheServesHitAndRecordsMiss(t *testing.T) {
	var stored int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/lookup":
			_ = json.NewEncoder(w).Encode(ReplayResult{Level: "miss"})
		case "/v1/store":
			atomic.AddInt32(&stored, 1)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "x", "ok": true})
		}
	}))
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	var agentCalls int32
	agent := func(_ context.Context, in string) (string, error) {
		atomic.AddInt32(&agentCalls, 1)
		return "answer:" + in, nil
	}
	cached := WithCache(agent, WithCacheOptions[string, string]{
		Cache:          c,
		ExtractGoal:    func(in string) string { return in },
		ExtractContext: func(in string) map[string]any { return map[string]any{"q": in} },
		ToOutput:       func(t *TrajectoryEntry, _ string) (string, error) { return t.Outcome, nil },
	})

	out, err := cached(context.Background(), "hello")
	if err != nil {
		t.Fatalf("cached: %v", err)
	}
	if out != "answer:hello" {
		t.Fatalf("unexpected output %q", out)
	}
	if atomic.LoadInt32(&agentCalls) != 1 {
		t.Fatalf("agent should have run once on miss, ran %d", agentCalls)
	}
	if atomic.LoadInt32(&stored) != 1 {
		t.Fatalf("expected one store on miss, got %d", stored)
	}
}
