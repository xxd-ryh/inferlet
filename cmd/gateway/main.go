// inferlet-gateway: OpenAI-compatible router in front of engine replicas.
package main

import (
	"log"
	"net/http"
	"os"

	"github.com/prometheus/client_golang/prometheus/promhttp"

	gateway "github.com/xxd-ryh/inferlet/internal/gateway"
)

func main() {
	// Explicit port flag/env; default 8080. Health checks are proxied? No —
	// /healthz is the gateway's own health, engines are probed by K8s directly.
	addr := os.Getenv("GATEWAY_ADDR")
	if addr == "" {
		addr = ":8080"
	}

	router := gateway.NewRouter(gateway.BackendsFromEnv())
	srv := gateway.NewServer(router)

	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.Handler())
	mux.Handle("/", srv.Handler())

	log.Printf("inferlet-gateway listening on %s, backends=%v", addr, gateway.BackendsFromEnv())
	if err := http.ListenAndServe(addr, mux); err != nil {
		log.Fatal(err)
	}
}
