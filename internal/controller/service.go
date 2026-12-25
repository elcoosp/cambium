package controller

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	cambiumv1 "github.com/elcoosp/cambium/api/cambium/v1"
	"github.com/elcoosp/cambium/pkg/cambium/v1/model"
)

// Server exposes a Controller over gRPC.
type Server struct {
	cambiumv1.UnimplementedCambiumServer
	ctrl *Controller
}

// NewServer wraps ctrl in a gRPC service implementation.
func NewServer(ctrl *Controller) *Server {
	return &Server{ctrl: ctrl}
}

// Place handles an idempotent placement request.
func (s *Server) Place(ctx context.Context, req *cambiumv1.PlaceRequest) (*cambiumv1.PlaceResponse, error) {
	view, batch, err := clusterFromProto(req)
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	assignments, err := s.ctrl.Place(ctx, req.GetRequestId(), view, batch)
	if err != nil {
		return nil, errToStatus(err)
	}
	resp := &cambiumv1.PlaceResponse{Assignments: make([]*cambiumv1.Assignment, 0, len(assignments))}
	for _, a := range assignments {
		resp.Assignments = append(resp.Assignments, &cambiumv1.Assignment{
			Sandbox: uint64(a.Sandbox),
			Host:    a.Host,
			Reason: &cambiumv1.Reason{
				TransferNs:   a.Reason.TransferNs,
				ContentionNs: a.Reason.ContentionNs,
				EvictionNs:   a.Reason.EvictionNs,
			},
		})
	}
	return resp, nil
}

// GrantLease grants or renews a sandbox lease.
func (s *Server) GrantLease(_ context.Context, req *cambiumv1.LeaseRequest) (*cambiumv1.LeaseReply, error) {
	lease, err := s.ctrl.GrantLease(model.SandboxID(req.GetSandboxId()), req.GetExecutorId(), time.Duration(req.GetTtlNanos()))
	if err != nil {
		return nil, errToStatus(err)
	}
	return leaseToProto(lease), nil
}

// RenewLease extends an active lease.
func (s *Server) RenewLease(_ context.Context, req *cambiumv1.LeaseRequest) (*cambiumv1.LeaseReply, error) {
	lease, err := s.ctrl.RenewLease(model.SandboxID(req.GetSandboxId()), req.GetExecutorId(), time.Duration(req.GetTtlNanos()))
	if err != nil {
		return nil, errToStatus(err)
	}
	return leaseToProto(lease), nil
}

// RevokeLease removes a lease and fences its epoch.
func (s *Server) RevokeLease(_ context.Context, req *cambiumv1.LeaseRequest) (*cambiumv1.LeaseReply, error) {
	if err := s.ctrl.RevokeLease(model.SandboxID(req.GetSandboxId()), req.GetExecutorId()); err != nil {
		return nil, errToStatus(err)
	}
	return &cambiumv1.LeaseReply{
		SandboxId:  req.GetSandboxId(),
		ExecutorId: req.GetExecutorId(),
		Epoch:      s.ctrl.Epoch(),
	}, nil
}

// SubmitResult accepts an epoch-fenced sandbox result.
func (s *Server) SubmitResult(_ context.Context, req *cambiumv1.SubmitResultRequest) (*cambiumv1.SubmitResultReply, error) {
	err := s.ctrl.SubmitResult(model.SandboxID(req.GetSandboxId()), req.GetExecutorId(), req.GetEpoch())
	if err != nil {
		return nil, errToStatus(err)
	}
	return &cambiumv1.SubmitResultReply{Accepted: true}, nil
}

// ReportState rebuilds controller state from an executor report.
func (s *Server) ReportState(_ context.Context, req *cambiumv1.ReportStateRequest) (*cambiumv1.ReportStateReply, error) {
	report := ExecutorReport{ExecutorID: req.GetExecutorId(), Epoch: req.GetEpoch()}
	for _, rs := range req.GetRunning() {
		report.Running = append(report.Running, ReportedSandbox{
			SandboxID: model.SandboxID(rs.GetSandboxId()),
			Parent:    model.SandboxID(rs.GetParent()),
			Host:      rs.GetHost(),
			Demand:    model.Resources{MilliCPU: rs.GetMilliCpu(), MemBytes: rs.GetMemBytes()},
			ExpiresAt: time.Unix(0, rs.GetExpiresUnixNano()),
		})
	}
	epoch, restored, err := s.ctrl.ReportState(report)
	if err != nil {
		return nil, errToStatus(err)
	}
	if restored < 0 || restored > math.MaxUint32 {
		return nil, status.Error(codes.Internal, "restored count out of range")
	}
	return &cambiumv1.ReportStateReply{Epoch: epoch, Restored: uint32(restored)}, nil //nolint:gosec // range checked above
}

func leaseToProto(l Lease) *cambiumv1.LeaseReply {
	return &cambiumv1.LeaseReply{
		SandboxId:       uint64(l.SandboxID),
		ExecutorId:      l.ExecutorID,
		Epoch:           l.Epoch,
		ExpiresUnixNano: l.ExpiresAt.UnixNano(),
	}
}

func errToStatus(err error) error {
	switch {
	case errors.Is(err, ErrStaleEpoch):
		return status.Error(codes.FailedPrecondition, err.Error())
	case errors.Is(err, ErrAlreadyAccepted):
		return status.Error(codes.AlreadyExists, err.Error())
	case errors.Is(err, ErrLeaseNotFound), errors.Is(err, ErrLeaseExpired):
		return status.Error(codes.NotFound, err.Error())
	case errors.Is(err, ErrEmptyRequestID):
		return status.Error(codes.InvalidArgument, err.Error())
	default:
		return status.Error(codes.Internal, err.Error())
	}
}

func clusterFromProto(req *cambiumv1.PlaceRequest) (*model.Cluster, []model.Sandbox, error) {
	view := &model.Cluster{
		Hosts:  make([]model.Host, 0, len(req.GetHosts())),
		Layers: make(map[model.LayerID]model.Layer, len(req.GetLayers())),
	}
	for _, l := range req.GetLayers() {
		id, err := layerID(l.GetId())
		if err != nil {
			return nil, nil, err
		}
		if l.GetBytes() < 0 {
			return nil, nil, fmt.Errorf("layer %x has negative bytes", id[:4])
		}
		view.Layers[id] = model.Layer{ID: id, Bytes: l.GetBytes()}
	}
	for _, h := range req.GetHosts() {
		capacity, err := resourcesFromProto(h.GetCapacity())
		if err != nil {
			return nil, nil, fmt.Errorf("host %d capacity: %w", h.GetId(), err)
		}
		free, err := resourcesFromProto(h.GetFree())
		if err != nil {
			return nil, nil, fmt.Errorf("host %d free: %w", h.GetId(), err)
		}
		if h.GetRunning() < 0 || h.GetLinkBytes() < 0 || h.GetCacheBytes() > math.MaxInt64 {
			return nil, nil, fmt.Errorf("host %d has negative resources", h.GetId())
		}
		cached := make(map[model.LayerID]struct{}, len(h.GetCached()))
		for _, raw := range h.GetCached() {
			id, err := layerID(raw)
			if err != nil {
				return nil, nil, err
			}
			cached[id] = struct{}{}
		}
		view.Hosts = append(view.Hosts, model.Host{
			ID:         h.GetId(),
			Capacity:   capacity,
			Free:       free,
			Running:    int(h.GetRunning()),
			Cached:     cached,
			Pinned:     map[model.LayerID]struct{}{},
			LinkBytes:  h.GetLinkBytes(),
			CacheBytes: h.GetCacheBytes(),
		})
	}
	batch := make([]model.Sandbox, 0, len(req.GetBatch()))
	for _, sb := range req.GetBatch() {
		layers := make([]model.LayerID, 0, len(sb.GetLayers()))
		for _, raw := range sb.GetLayers() {
			id, err := layerID(raw)
			if err != nil {
				return nil, nil, err
			}
			layers = append(layers, id)
		}
		demand, err := resourcesFromProto(sb.GetDemand())
		if err != nil {
			return nil, nil, fmt.Errorf("sandbox %d demand: %w", sb.GetId(), err)
		}
		batch = append(batch, model.Sandbox{
			ID:     model.SandboxID(sb.GetId()),
			Parent: model.SandboxID(sb.GetParent()),
			Layers: layers,
			Demand: demand,
		})
	}
	return view, batch, nil
}

func resourcesFromProto(r *cambiumv1.Resources) (model.Resources, error) {
	if r == nil {
		return model.Resources{}, nil
	}
	if r.GetMilliCpu() < 0 || r.GetMemBytes() < 0 {
		return model.Resources{}, fmt.Errorf("negative resource value (milli_cpu=%d mem_bytes=%d)", r.GetMilliCpu(), r.GetMemBytes())
	}
	return model.Resources{MilliCPU: r.GetMilliCpu(), MemBytes: r.GetMemBytes()}, nil
}

func layerID(raw []byte) (model.LayerID, error) {
	var id model.LayerID
	if len(raw) != len(id) {
		return id, fmt.Errorf("layer id must be %d bytes, got %d", len(id), len(raw))
	}
	copy(id[:], raw)
	return id, nil
}
