// mockengine is a zero-GPU OpenAI-compatible engine used by the kind demo.
// It streams canned tokens so users can validate the whole stack (CRD ->
// operator -> gateway -> Grafana) on a laptop without downloading model
// weights. It is NOT for production — production paths use vLLM/SGLang.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"time"
)

func main() {
	addr := flag.String("addr", ":8000", "listen address")
	model := flag.String("model", "inferlet-demo", "served model name")
	flag.Parse()

	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.HandleFunc("/v1/models", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"object": "list",
			"data":   []any{map[string]any{"id": *model, "object": "model"}},
		})
	})
	mux.HandleFunc("/v1/chat/completions", chatHandler(*model))
	mux.HandleFunc("/v1/completions", completionHandler(*model))

	log.Printf("mockengine listening on %s (model=%s)", *addr, *model)
	if err := http.ListenAndServe(*addr, mux); err != nil {
		log.Fatal(err)
	}
}

type chatReq struct {
	Model    string `json:"model"`
	Stream   bool   `json:"stream"`
	Messages []struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	} `json:"messages"`
}

func lastUserText(req *chatReq) string {
	for i := len(req.Messages) - 1; i >= 0; i-- {
		if req.Messages[i].Role == "user" {
			return req.Messages[i].Content
		}
	}
	return ""
}

func completionID() string { return fmt.Sprintf("cmpl-%d", time.Now().UnixNano()) }

func chatHandler(model string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req chatReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, `{"error":"bad request"}`, http.StatusBadRequest)
			return
		}
		reply := fmt.Sprintf(
			"[inferlet-demo] You asked: %q. This response is served by the inferlet demo engine — "+
				"swap in a real model by editing the InferenceService spec.model.uri.", lastUserText(&req))

		if !req.Stream {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(chatResponse(model, reply))
			return
		}

		// SSE streaming, OpenAI-compatible chunks.
		w.Header().Set("Content-Type", "text/event-stream")
		fl, _ := w.(http.Flusher)
		id := completionID()
		for _, word := range splitWords(reply) {
			chunk := map[string]any{
				"id": id, "object": "chat.completion.chunk",
				"choices": []any{map[string]any{
					"delta": map[string]any{"content": word + " "}, "index": 0,
				}},
			}
			fmt.Fprintf(w, "data: %s\n\n", mustJSON(chunk))
			if fl != nil {
				fl.Flush()
			}
			time.Sleep(15 * time.Millisecond)
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
		if fl != nil {
			fl.Flush()
		}
	}
}

func completionHandler(model string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Prompt string `json:"prompt"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": completionID(), "object": "text_completion", "model": model,
			"choices": []any{map[string]any{"text": fmt.Sprintf("[inferlet-demo] echo: %s", req.Prompt), "index": 0}},
		})
	}
}

func chatResponse(model, reply string) map[string]any {
	return map[string]any{
		"id": completionID(), "object": "chat.completion", "model": model,
		"choices": []any{map[string]any{
			"message": map[string]any{"role": "assistant", "content": reply}, "index": 0,
		}},
		"usage": map[string]int{"prompt_tokens": 0, "completion_tokens": 0, "total_tokens": 0},
	}
}

func splitWords(s string) []string {
	var out []string
	cur := ""
	for _, r := range s {
		cur += string(r)
		if r == ' ' {
			out = append(out, cur)
			cur = ""
		}
	}
	if cur != "" {
		out = append(out, cur)
	}
	return out
}

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(b)
}
