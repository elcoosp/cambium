package controller

import (
	"encoding/json"
	"net/http"
	"sync/atomic"

	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
)

// ServiceName is the fully qualified gRPC service name registered on the
// controller server and reported by the gRPC health service.
const ServiceName = "cambium.v1.Cambium"

// Health tracks readiness. A server reports SERVING and ready from startup
// until shutdown begins, when it flips to NOT_SERVING / HTTP 503 while
// in-flight RPCs drain.
type Health struct {
	ready atomic.Bool
	grpc  *health.Server
}

// NewHealth returns a Health that starts not ready.
func NewHealth() *Health {
	h := &Health{grpc: health.NewServer()}
	h.SetReady(false)
	return h
}

// SetReady flips readiness for both the gRPC health service and the HTTP
// /readyz endpoint.
func (h *Health) SetReady(ready bool) {
	h.ready.Store(ready)
	status := healthpb.HealthCheckResponse_NOT_SERVING
	if ready {
		status = healthpb.HealthCheckResponse_SERVING
	}
	h.grpc.SetServingStatus("", status)
	h.grpc.SetServingStatus(ServiceName, status)
}

// Ready reports the current readiness state.
func (h *Health) Ready() bool { return h.ready.Load() }

func (h *Health) register(srv *grpc.Server) {
	healthpb.RegisterHealthServer(srv, h.grpc)
}

// HTTPHandler serves /healthz (liveness) and /readyz (readiness). /healthz
// returns 200 while the process is up; /readyz returns 200 when ready and 503
// with {"status":"draining"} once shutdown has started.
func (h *Health) HTTPHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		writeStatus(w, http.StatusOK, "ok")
	})
	mux.HandleFunc("/readyz", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if h.Ready() {
			writeStatus(w, http.StatusOK, "ready")
			return
		}
		writeStatus(w, http.StatusServiceUnavailable, "draining")
	})
	return mux
}

func writeStatus(w http.ResponseWriter, code int, status string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"status": status})
}
