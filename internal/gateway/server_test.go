package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const longSystemPrompt = "You are the customer support assistant for Acme Robotics " +
	"answering questions about orders shipping returns warranty coverage installation " +
	"scheduling maintenance plans and enterprise volume licensing across all regions " +
	"while following escalation rules and keeping replies concise professional and accurate " +
	"for every customer segment we serve today"

func TestPrefixKeyStableForSamePrefix(t *testing.T) {
	r := NewRouter([]string{"a:8000", "b:8000"})
	// System prompt (>32 words) identical, user turns differ → the truncated
	// prefix must hash equal so affinity sticks across conversation turns.
	body1 := []byte(`{"messages":[{"role":"system","content":"` + longSystemPrompt + `"},{"role":"user","content":"hi there today"}]}`)
	body2 := []byte(`{"messages":[{"role":"system","content":"` + longSystemPrompt + `"},{"role":"user","content":"different question entirely"}]}`)

	k1 := r.PrefixKey(body1)
	k2 := r.PrefixKey(body2)
	if k1 != k2 {
		t.Fatalf("same >32-word prefix should hash equal: %d vs %d", k1, k2)
	}
}

func TestPrefixKeyDiffersWhenPrefixDiffers(t *testing.T) {
	r := NewRouter([]string{"a:8000", "b:8000"})
	body1 := []byte(`{"messages":[{"role":"system","content":"` + longSystemPrompt + `"}]}`)
	body2 := []byte(`{"messages":[{"role":"system","content":"` + strings.Repeat("totally different words here ", 8) + `"}]}`)

	k1 := r.PrefixKey(body1)
	k2 := r.PrefixKey(body2)
	if k1 == k2 {
		t.Fatal("different prefixes should hash differently")
	}
}

func TestPickAffinitySticky(t *testing.T) {
	r := NewRouter([]string{"a:8000", "b:8000"})
	key := r.PrefixKey([]byte(`{"messages":[{"role":"user","content":"prefix affinity test body words here enough"}]}`))

	first := r.Pick(key)
	for i := 0; i < 20; i++ {
		got := r.Pick(key)
		if got.ID != first.ID {
			t.Fatalf("affinity broke at iter %d: %s != %s", i, got.ID, first.ID)
		}
	}
}

func TestPickFallbackFailoverOnLoad(t *testing.T) {
	r := NewRouter([]string{"a:8000", "b:8000"})
	first := r.Pick(0)
	r.Acquire(first) // make first busy
	second := r.Pick(0)
	if second.ID == first.ID {
		t.Fatalf("expected failover to other backend when first is busy, got %s", second.ID)
	}
}

// End-to-end: request flows through the gateway proxy and reaches the backend
// with routing headers set; the response is proxied back intact.
func TestGatewayProxiesToBackend(t *testing.T) {
	var gotRoutingHeader, gotBody string
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		gotRoutingHeader = req.Header.Get("X-Inferlet-Routed-By")
		b := make([]byte, 4096)
		n, _ := req.Body.Read(b)
		gotBody = string(b[:n])
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"id":"cmpl-1","object":"chat.completion","choices":[{"message":{"role":"assistant","content":"pong"},"index":0}]}`))
	}))
	defer backend.Close()

	addr := strings.TrimPrefix(backend.URL, "http://")
	s := NewServer(NewRouter([]string{addr}))

	gw := httptest.NewServer(s.Handler())
	defer gw.Close()

	resp, err := http.Post(gw.URL+"/v1/chat/completions", "application/json",
		strings.NewReader(`{"model":"m","messages":[{"role":"user","content":"ping hello world"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
	if gotRoutingHeader != "prefix_affinity" && gotRoutingHeader != "least_inflight" {
		t.Fatalf("routing header missing/invalid: %q", gotRoutingHeader)
	}
	if !strings.Contains(gotBody, `"model":"m"`) {
		t.Fatalf("backend did not receive the request body: %q", gotBody)
	}

	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if len(out.Choices) == 0 || out.Choices[0].Message.Content != "pong" {
		t.Fatalf("response not proxied back correctly: %+v", out)
	}
}

func TestHealthAndMetrics(t *testing.T) {
	s := NewServer(NewRouter([]string{"127.0.0.1:8000"}))
	gw := httptest.NewServer(s.Handler())
	defer gw.Close()

	if resp, err := http.Get(gw.URL + "/healthz"); err != nil || resp.StatusCode != 200 {
		t.Fatalf("healthz failed: %v %v", err, resp)
	}
	resp, err := http.Get(gw.URL + "/metrics")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("metrics failed: %v %v", err, resp)
	}
}
