// Package gateway implements the OpenAI-compatible inference gateway with
// prefix-cache-aware routing: requests sharing a prompt prefix land on the
// same replica, so the engine's KV-cache (prefix caching) is actually reused
// instead of cold-computed per round-robin hop.
package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Backend is one engine replica (typically a K8s Service fronting vLLM/SGLang).
type Backend struct {
	ID   string
	Addr string // host:port

	// inflight counts requests currently routed here — the least-loaded signal.
	inflight int64
}

// Router picks a backend per request.
//
// Routing policy (in order):
//  1. prefix affinity — if the prompt-prefix key is owned by a backend, use it
//  2. least inflight  — otherwise the least busy backend
//
// Prefix keys are hashed from the first N words of the flattened prompt
// (N = PrefixWords). In multi-turn chat, the system prompt + early turns are
// stable, so the key is stable across conversation turns — exactly the
// scenario where engine prefix caching pays off.
type Router struct {
	mu          sync.Mutex
	backends    []*Backend
	PrefixWords int
	prefixOwner map[uint64]string // prefixKey -> backend ID (LRU-evicted)

	prefixHits   prometheus.Counter
	prefixMisses prometheus.Counter
}

const (
	maxPrefixOwners = 100_000 // cap memory; eviction drops ~10% when full
)

func NewRouter(backends []string) *Router {
	r := &Router{
		PrefixWords: 32,
		prefixOwner: make(map[uint64]string),
		prefixHits: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "inferlet_gateway_prefix_cache_hits_total",
			Help: "Requests routed by prefix-cache affinity",
		}),
		prefixMisses: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "inferlet_gateway_prefix_cache_misses_total",
			Help: "Requests routed without prefix affinity",
		}),
	}
	for i, addr := range backends {
		r.backends = append(r.backends, &Backend{
			ID:   fmt.Sprintf("backend-%d", i),
			Addr: addr,
		})
	}
	// Idempotent registration: multiple gateway instances (tests, hot-reload)
	// must not panic on duplicate metric names.
	if err := prometheus.Register(r); err != nil {
		var are prometheus.AlreadyRegisteredError
		if !errors.As(err, &are) {
			panic(err)
		}
	}
	return r
}

func (r *Router) Describe(ch chan<- *prometheus.Desc) {
	r.prefixHits.Describe(ch)
	r.prefixMisses.Describe(ch)
}

func (r *Router) Collect(ch chan<- prometheus.Metric) {
	r.prefixHits.Collect(ch)
	r.prefixMisses.Collect(ch)
}

// PrefixKey flattens messages/prompt to a stable text blob and hashes the
// first PrefixWords words. It is deliberately cheap (no tokenizer): word
// hashing approximates token prefix stability at O(prompt) cost — well inside
// the 2ms routing budget even for 8k-token prompts.
func (r *Router) PrefixKey(body []byte) uint64 {
	var flat strings.Builder
	var payload struct {
		Prompt   string `json:"prompt"`
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(body, &payload); err == nil {
		for _, m := range payload.Messages {
			flat.WriteString(string(m.Content))
			flat.WriteByte('\n')
		}
		if payload.Prompt != "" {
			flat.WriteString(payload.Prompt)
		}
	} else {
		flat.Write(body) // opaque fallback; still deterministic
	}

	words := strings.Fields(flat.String())
	if len(words) > r.PrefixWords {
		words = words[:r.PrefixWords]
	}
	h := fnv.New64a()
	h.Write([]byte(strings.Join(words, " ")))
	return h.Sum64()
}

// Pick returns the backend for this request (affinity via key, or least-inflight).
func (r *Router) Pick(key uint64) *Backend {
	r.mu.Lock()
	defer r.mu.Unlock()

	if key != 0 {
		if id, ok := r.prefixOwner[key]; ok {
			for _, b := range r.backends {
				if b.ID == id {
					r.prefixHits.Inc()
					return b
				}
			}
		}
	}

	// Least-inflight fallback; stable tiebreak by ID for determinism.
	var best *Backend
	for _, b := range r.backends {
		if best == nil || b.inflight < best.inflight || (b.inflight == best.inflight && b.ID < best.ID) {
			best = b
		}
	}
	r.prefixMisses.Inc()

	if key != 0 && best != nil {
		if len(r.prefixOwner) >= maxPrefixOwners {
			r.evictLocked()
		}
		r.prefixOwner[key] = best.ID
	}
	return best
}

// Acquire marks a request starting on this backend (inflight bookkeeping).
func (r *Router) Acquire(b *Backend) {
	r.mu.Lock()
	b.inflight++
	r.mu.Unlock()
}

// RequestDone marks a request finished (inflight bookkeeping).
func (r *Router) RequestDone(b *Backend) {
	r.mu.Lock()
	b.inflight--
	r.mu.Unlock()
}

func (r *Router) evictLocked() {
	// Map iteration order is random in Go; drop ~10% entries. The real cache
	// is the engine's KV cache anyway — losing a gateway pointer only costs
	// one miss, not correctness.
	n := maxPrefixOwners / 10
	for k := range r.prefixOwner {
		if n <= 0 {
			break
		}
		delete(r.prefixOwner, k)
		n--
	}
}

// ctxKeyBackend carries the chosen backend through the request context so a
// single shared ReverseProxy (and its Director) stays race-free.
type ctxKeyBackend struct{}

// registerIdempotent registers collectors with the default registry without
// panicking on duplicate metric names (multi-instance / test scenarios).
func registerIdempotent(cs ...prometheus.Collector) {
	for _, c := range cs {
		if err := prometheus.Register(c); err != nil {
			var are prometheus.AlreadyRegisteredError
			if !errors.As(err, &are) {
				panic(err)
			}
		}
	}
}

// Serve is the HTTP surface: OpenAI-compatible passthrough + ops endpoints.
type Server struct {
	Router *Router
	proxy  *httputil.ReverseProxy
	reqLat *prometheus.HistogramVec
	reqTot *prometheus.CounterVec
}

func NewServer(router *Router) *Server {
	s := &Server{
		Router: router,
		reqLat: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "inferlet_gateway_request_duration_seconds",
			Help:    "End-to-end request latency (client-perceived, incl. queueing).",
			Buckets: []float64{.05, .1, .25, .5, 1, 2.5, 5, 10, 30, 60},
		}, []string{"route"}),
		reqTot: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "inferlet_gateway_requests_total",
			Help: "Requests by routing outcome.",
		}, []string{"route"}),
	}
	registerIdempotent(s.reqLat, s.reqTot)

	// One ReverseProxy for all backends. The Director resolves the backend
	// from the request context — no shared mutable state per request.
	s.proxy = &httputil.ReverseProxy{
		Director: func(req *http.Request) {
			if addr, ok := req.Context().Value(ctxKeyBackend{}).(string); ok {
				target := &url.URL{Scheme: "http", Host: addr}
				req.URL.Scheme = target.Scheme
				req.URL.Host = target.Host
				req.Host = target.Host
			}
		},
		// Engine outages must fail fast at the gateway, not hang to the 60s cap.
		Transport: &http.Transport{
			MaxIdleConnsPerHost: 64,
			DialContext: (&net.Dialer{
				Timeout:   3 * time.Second, // connect budget = health-check SLO
				KeepAlive: 30 * time.Second,
			}).DialContext,
		},
	}
	return s
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.Handle("/metrics", promhttp.Handler())
	mux.HandleFunc("/v1/chat/completions", s.openai())
	mux.HandleFunc("/v1/completions", s.openai())
	mux.HandleFunc("/v1/models", s.listModels())
	return mux
}

func (s *Server) openai() http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		start := time.Now()

		body, err := io.ReadAll(req.Body)
		if err != nil {
			http.Error(w, `{"error":"failed to read request body"}`, http.StatusBadRequest)
			return
		}
		req.Body.Close()

		key := s.Router.PrefixKey(body)
		b := s.Router.Pick(key)
		if b == nil {
			http.Error(w, `{"error":"no healthy backends"}`, http.StatusServiceUnavailable)
			s.reqTot.WithLabelValues("no_backend").Inc()
			return
		}
		s.Router.Acquire(b)
		defer func() {
			s.Router.RequestDone(b)
			s.reqLat.WithLabelValues(routeClass(key != 0)).Observe(time.Since(start).Seconds())
			s.reqTot.WithLabelValues(routeClass(key != 0)).Inc()
		}()

		// Route-level timeout: 60s per request (PRD reliability budget).
		ctx, cancel := context.WithTimeout(req.Context(), 60*time.Second)
		defer cancel()

		proxyReq := req.Clone(ctx)
		proxyReq.Body = io.NopCloser(bytes.NewReader(body))
		proxyReq.ContentLength = int64(len(body))
		proxyReq.Header.Set("X-Inferlet-Backend", b.ID)
		proxyReq.Header.Set("X-Inferlet-Routed-By", routeClass(key != 0))
		proxyReq = proxyReq.WithContext(context.WithValue(ctx, ctxKeyBackend{}, b.Addr))
		s.proxy.ServeHTTP(w, proxyReq)
	}
}

func routeClass(affinity bool) string {
	if affinity {
		return "prefix_affinity"
	}
	return "least_inflight"
}

func (s *Server) listModels() http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		s.Router.mu.Lock()
		ids := make([]string, 0, len(s.Router.backends))
		for _, b := range s.Router.backends {
			ids = append(ids, b.ID)
		}
		s.Router.mu.Unlock()
		sort.Strings(ids)
		_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": ids})
	}
}

// BackendsFromEnv parses BACKENDS="host:port,host:port".
func BackendsFromEnv() []string {
	raw := os.Getenv("BACKENDS")
	if raw == "" {
		raw = "127.0.0.1:8000"
	}
	var out []string
	for _, a := range strings.Split(raw, ",") {
		a = strings.TrimSpace(a)
		if a != "" {
			out = append(out, a)
		}
	}
	return out
}
