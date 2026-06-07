package pomerene

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// DefaultEndpoint is the managed Pomerene Cloud API.
const DefaultEndpoint = "https://api.pomerene.io"

// Client talks to the Pomerene Cloud API. It is safe for concurrent use.
//
// Resilience mirrors the TypeScript SDK: Lookup fails open by default (returns
// a synthetic miss on transport failure so your agent runs live instead of
// erroring), Store fails closed (a dropped write is worse than a loud error),
// retries with backoff on 5xx/408/429/network errors, and a circuit breaker
// that short-circuits after 5 consecutive failures for 30s.
type Client struct {
	endpoint       string
	apiKey         string
	httpClient     *http.Client
	maxRetries     int
	lookupFailOpen bool
	storeFailOpen  bool

	mu                  sync.Mutex
	consecutiveFailures int
	circuitOpenUntil    time.Time
}

// Option configures a Client.
type Option func(*Client)

// WithEndpoint overrides the API base URL (e.g. for self-hosted cloud).
func WithEndpoint(url string) Option { return func(c *Client) { c.endpoint = url } }

// WithHTTPClient supplies a custom *http.Client (timeouts, transport, tracing).
func WithHTTPClient(h *http.Client) Option { return func(c *Client) { c.httpClient = h } }

// WithMaxRetries sets retry attempts on retryable errors (default 3).
func WithMaxRetries(n int) Option { return func(c *Client) { c.maxRetries = n } }

// WithLookupFailOpen toggles fail-open on Lookup (default true).
func WithLookupFailOpen(b bool) Option { return func(c *Client) { c.lookupFailOpen = b } }

// WithStoreFailOpen toggles fail-open on Store (default false).
func WithStoreFailOpen(b bool) Option { return func(c *Client) { c.storeFailOpen = b } }

// New builds a Client. apiKey must look like atc_live_… or atc_test_….
func New(apiKey string, opts ...Option) (*Client, error) {
	if !strings.HasPrefix(apiKey, "atc_live_") && !strings.HasPrefix(apiKey, "atc_test_") {
		return nil, errors.New("pomerene: apiKey must look like atc_live_... or atc_test_...")
	}
	c := &Client{
		endpoint:       DefaultEndpoint,
		apiKey:         apiKey,
		httpClient:     &http.Client{Timeout: 30 * time.Second},
		maxRetries:     3,
		lookupFailOpen: true,
		storeFailOpen:  false,
	}
	for _, o := range opts {
		o(c)
	}
	c.endpoint = strings.TrimRight(c.endpoint, "/")
	return c, nil
}

// Lookup checks the cache for a goal + context. On transport failure with
// fail-open (the default) it returns a synthetic miss and a nil error.
func (c *Client) Lookup(ctx context.Context, goal string, contextMap map[string]any) (ReplayResult, error) {
	return c.lookup(ctx, map[string]any{"goal": goal, "context": orEmpty(contextMap)})
}

// LookupWithFallback runs the R10 cascade: specific path first, abstract goal
// fallback. Pass an empty abstractGoal to behave like Lookup.
func (c *Client) LookupWithFallback(ctx context.Context, goal string, contextMap map[string]any, abstractGoal string) (ReplayResult, error) {
	body := map[string]any{"goal": goal, "context": orEmpty(contextMap)}
	if abstractGoal != "" {
		body["abstractGoal"] = abstractGoal
	}
	return c.lookup(ctx, body)
}

func (c *Client) lookup(ctx context.Context, body any) (ReplayResult, error) {
	out := ReplayResult{Level: "miss"} // fail-open default value
	err := c.callWithFallback(ctx, http.MethodPost, "/v1/lookup", body, &out, c.lookupFailOpen)
	return out, err
}

// Store persists a trajectory. ContextSnapshot on the entry should already be
// classified; if you'd rather let the server classify, leave it empty and use
// StoreWithContext.
func (c *Client) Store(ctx context.Context, entry StorableEntry) error {
	return c.StoreWithContext(ctx, entry, nil)
}

// StoreWithContext persists a trajectory and, when rawContext is non-nil and the
// entry has no ContextSnapshot, lets the server classify rawContext (keeping
// store/lookup symmetric without a client-side classifier).
func (c *Client) StoreWithContext(ctx context.Context, entry StorableEntry, rawContext map[string]any) error {
	body := map[string]any{"entry": entry}
	if rawContext != nil {
		body["context"] = rawContext
	}
	var out struct {
		ID string `json:"id"`
		OK bool   `json:"ok"`
	}
	return c.callWithFallback(ctx, http.MethodPost, "/v1/store", body, &out, c.storeFailOpen)
}

// Stats returns this tenant's last-24h aggregates and monthly quota usage.
// Stats never fails open — observability should surface the real status.
func (c *Client) Stats(ctx context.Context) (Stats, error) {
	var out Stats
	err := c.requestWithRetries(ctx, http.MethodGet, "/v1/stats", nil, &out)
	return out, err
}

// ResetCircuit clears the circuit breaker (useful in tests or after recovery).
func (c *Client) ResetCircuit() {
	c.mu.Lock()
	c.consecutiveFailures = 0
	c.circuitOpenUntil = time.Time{}
	c.mu.Unlock()
}

func (c *Client) callWithFallback(ctx context.Context, method, path string, body, out any, failOpen bool) error {
	c.mu.Lock()
	if c.circuitOpenUntil.After(time.Now()) {
		c.mu.Unlock()
		if failOpen {
			return nil
		}
		return fmt.Errorf("pomerene %s: circuit breaker open", path)
	}
	c.mu.Unlock()

	err := c.requestWithRetries(ctx, method, path, body, out)

	c.mu.Lock()
	if err != nil {
		c.consecutiveFailures++
		if c.consecutiveFailures >= 5 {
			c.circuitOpenUntil = time.Now().Add(30 * time.Second)
		}
	} else {
		c.consecutiveFailures = 0
		c.circuitOpenUntil = time.Time{}
	}
	c.mu.Unlock()

	if err != nil && failOpen {
		return nil
	}
	return err
}

func (c *Client) requestWithRetries(ctx context.Context, method, path string, body, out any) error {
	var lastErr error
	for attempt := 0; attempt <= c.maxRetries; attempt++ {
		err := c.requestOnce(ctx, method, path, body, out)
		if err == nil {
			return nil
		}
		lastErr = err
		if !isRetryable(err) || attempt == c.maxRetries {
			return err
		}
		select {
		case <-time.After(backoff(attempt)):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return lastErr
}

func (c *Client) requestOnce(ctx context.Context, method, path string, body, out any) error {
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.endpoint+path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "pomerene-go")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return &httpError{network: true, msg: err.Error()}
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &httpError{status: resp.StatusCode, msg: fmt.Sprintf("HTTP %d: %s", resp.StatusCode, truncate(string(data), 300))}
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("pomerene %s: decode response: %w", path, err)
		}
	}
	return nil
}

type httpError struct {
	status  int
	network bool
	msg     string
}

func (e *httpError) Error() string { return "pomerene: " + e.msg }

// Retryable: 5xx, 408, 429, and network errors. 4xx (except 408/429) fail fast.
func isRetryable(err error) bool {
	var he *httpError
	if errors.As(err, &he) {
		if he.network {
			return true
		}
		return he.status >= 500 || he.status == 408 || he.status == 429
	}
	return false
}

func backoff(attempt int) time.Duration {
	switch attempt {
	case 0:
		return 100 * time.Millisecond
	case 1:
		return 500 * time.Millisecond
	default:
		return 2 * time.Second
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

func orEmpty(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return m
}
