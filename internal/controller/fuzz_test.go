package controller

import (
	"context"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	cambiumv1 "github.com/elcoosp/cambium/api/cambium/v1"
	"github.com/elcoosp/cambium/internal/clock"
	"github.com/elcoosp/cambium/pkg/cambium/v1/model"
	"github.com/elcoosp/cambium/pkg/cambium/v1/placement"
)

const fuzzNowUnix = int64(1_700_000_000)

func newFuzzServer(t *testing.T) *Server {
	t.Helper()
	ctrl, err := New(Options{
		ID:                  1,
		LeaseDuration:       30 * time.Second,
		Placer:              placement.NewPlacer(1<<30, map[string]int64{placement.StageCompile: 1}),
		Clock:               clock.NewFake(time.Unix(fuzzNowUnix, 0)),
		MaxPlacementRecords: 64,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return NewServer(ctrl)
}

func FuzzPlaceEndpoint(f *testing.F) {
	seed := &cambiumv1.PlaceRequest{
		RequestId: "fuzz-seed",
		Layers:    []*cambiumv1.Layer{{Id: make([]byte, 32), Bytes: 4096}},
		Hosts: []*cambiumv1.Host{{
			Id:         1,
			Capacity:   &cambiumv1.Resources{MilliCpu: 4000, MemBytes: 1 << 30},
			Free:       &cambiumv1.Resources{MilliCpu: 4000, MemBytes: 1 << 30},
			LinkBytes:  1 << 30,
			CacheBytes: 1 << 30,
		}},
		Batch: []*cambiumv1.Sandbox{{
			Id:     7,
			Layers: [][]byte{make([]byte, 32)},
			Demand: &cambiumv1.Resources{MilliCpu: 1000, MemBytes: 1 << 20},
		}},
	}
	if raw, err := proto.Marshal(seed); err == nil {
		f.Add(raw)
	}
	f.Add([]byte{})
	f.Add([]byte{0xff, 0xff, 0xff})
	f.Fuzz(func(t *testing.T, data []byte) {
		var req cambiumv1.PlaceRequest
		if err := proto.Unmarshal(data, &req); err != nil {
			return
		}
		srv := newFuzzServer(t)
		resp, err := srv.Place(context.Background(), &req)
		if err != nil {
			return
		}
		if len(resp.GetAssignments()) != len(req.GetBatch()) {
			t.Fatalf("assignments = %d, batch = %d", len(resp.GetAssignments()), len(req.GetBatch()))
		}
		hosts := make(map[uint32]struct{}, len(req.GetHosts()))
		for _, h := range req.GetHosts() {
			hosts[h.GetId()] = struct{}{}
		}
		for _, a := range resp.GetAssignments() {
			if a.GetHost() != model.UnassignedHost {
				if _, ok := hosts[a.GetHost()]; !ok {
					t.Fatalf("assigned unknown host %d", a.GetHost())
				}
			}
			if r := a.GetReason(); r != nil {
				if r.GetTransferNs() < 0 || r.GetContentionNs() < 0 || r.GetEvictionNs() < 0 {
					t.Fatalf("negative reason: %+v", r)
				}
			}
		}
		if req.GetRequestId() != "" {
			replay, err := srv.Place(context.Background(), &req)
			if err != nil {
				t.Fatalf("idempotent replay failed: %v", err)
			}
			if len(replay.GetAssignments()) != len(resp.GetAssignments()) {
				t.Fatalf("replay assignment count %d != %d", len(replay.GetAssignments()), len(resp.GetAssignments()))
			}
			for i := range resp.GetAssignments() {
				if !proto.Equal(resp.GetAssignments()[i], replay.GetAssignments()[i]) {
					t.Fatalf("replay assignment %d changed: %v != %v", i, replay.GetAssignments()[i], resp.GetAssignments()[i])
				}
			}
		}
	})
}

func FuzzLeaseEndpoints(f *testing.F) {
	for _, seed := range []*cambiumv1.LeaseRequest{
		{SandboxId: 1, ExecutorId: 2, TtlNanos: int64(time.Second)},
		{SandboxId: 0, ExecutorId: 0, TtlNanos: 0},
		{SandboxId: 42, ExecutorId: 7, TtlNanos: -1},
	} {
		if raw, err := proto.Marshal(seed); err == nil {
			f.Add(raw)
		}
	}
	f.Add([]byte{})
	f.Add([]byte{0xff, 0xff, 0xff, 0xff})
	f.Fuzz(func(t *testing.T, data []byte) {
		var req cambiumv1.LeaseRequest
		if err := proto.Unmarshal(data, &req); err != nil {
			return
		}
		srv := newFuzzServer(t)
		ctx := context.Background()
		lease, err := srv.GrantLease(ctx, &req)
		if err != nil {
			if _, rerr := srv.RenewLease(ctx, &req); rerr == nil {
				t.Fatal("RenewLease succeeded after GrantLease failed")
			}
			return
		}
		if lease.GetEpoch() == 0 {
			t.Fatal("GrantLease returned epoch 0")
		}
		renewed, err := srv.RenewLease(ctx, &req)
		if err != nil {
			t.Fatalf("RenewLease after successful GrantLease failed: %v", err)
		}
		if renewed.GetEpoch() != lease.GetEpoch() {
			t.Fatalf("RenewLease changed epoch %d -> %d", lease.GetEpoch(), renewed.GetEpoch())
		}
		submit := &cambiumv1.SubmitResultRequest{SandboxId: req.GetSandboxId(), ExecutorId: req.GetExecutorId(), Epoch: lease.GetEpoch()}
		if _, err := srv.SubmitResult(ctx, submit); err != nil {
			t.Fatalf("SubmitResult with granted epoch failed: %v", err)
		}
		if _, err := srv.SubmitResult(ctx, submit); status.Code(err) != codes.AlreadyExists {
			t.Fatalf("duplicate SubmitResult code = %v, want AlreadyExists", status.Code(err))
		}
		if _, err := srv.RevokeLease(ctx, &req); err != nil {
			t.Fatalf("RevokeLease failed: %v", err)
		}
		if _, err := srv.SubmitResult(ctx, submit); status.Code(err) != codes.FailedPrecondition {
			t.Fatalf("SubmitResult after revoke code = %v, want FailedPrecondition", status.Code(err))
		}
		if _, err := srv.RevokeLease(ctx, &req); status.Code(err) != codes.NotFound {
			t.Fatalf("second RevokeLease code = %v, want NotFound", status.Code(err))
		}
	})
}

func FuzzReportState(f *testing.F) {
	seed := &cambiumv1.ReportStateRequest{
		ExecutorId: 3,
		Epoch:      5,
		Running: []*cambiumv1.ReportedSandbox{{
			SandboxId:       1,
			Parent:          0,
			Host:            2,
			MilliCpu:        1000,
			MemBytes:        1 << 20,
			ExpiresUnixNano: time.Unix(fuzzNowUnix+3600, 0).UnixNano(),
		}},
	}
	if raw, err := proto.Marshal(seed); err == nil {
		f.Add(raw)
	}
	f.Add([]byte{})
	f.Add([]byte{0xff, 0xff, 0xff})
	f.Fuzz(func(t *testing.T, data []byte) {
		var req cambiumv1.ReportStateRequest
		if err := proto.Unmarshal(data, &req); err != nil {
			return
		}
		srv := newFuzzServer(t)
		resp, err := srv.ReportState(context.Background(), &req)
		if err != nil {
			return
		}
		if resp.GetRestored() > uint32(len(req.GetRunning())) {
			t.Fatalf("restored %d > reported %d", resp.GetRestored(), len(req.GetRunning()))
		}
		// Replaying the same report must be accepted without panicking.
		replay, err := srv.ReportState(context.Background(), &req)
		if err != nil {
			t.Fatalf("replayed ReportState failed: %v", err)
		}
		if replay.GetEpoch() < resp.GetEpoch() {
			t.Fatalf("replay epoch went backwards: %d < %d", replay.GetEpoch(), resp.GetEpoch())
		}
	})
}

func FuzzAPIResponseDecode(f *testing.F) {
	seeds := []proto.Message{
		&cambiumv1.PlaceResponse{Assignments: []*cambiumv1.Assignment{{Sandbox: 1, Host: 2, Reason: &cambiumv1.Reason{TransferNs: 1}}}},
		&cambiumv1.LeaseReply{SandboxId: 1, ExecutorId: 2, Epoch: 3, ExpiresUnixNano: 4},
		&cambiumv1.SubmitResultReply{Accepted: true},
		&cambiumv1.ReportStateReply{Epoch: 3, Restored: 1},
	}
	for _, seed := range seeds {
		if raw, err := proto.Marshal(seed); err == nil {
			f.Add(raw)
		}
	}
	f.Add([]byte{})
	f.Add([]byte{0xff, 0xff, 0xff})
	f.Fuzz(func(_ *testing.T, data []byte) {
		var place cambiumv1.PlaceResponse
		var lease cambiumv1.LeaseReply
		var submit cambiumv1.SubmitResultReply
		var report cambiumv1.ReportStateReply
		_ = proto.Unmarshal(data, &place)
		_ = proto.Unmarshal(data, &lease)
		_ = proto.Unmarshal(data, &submit)
		_ = proto.Unmarshal(data, &report)
		_ = proto.Size(&place)
		_ = proto.Size(&lease)
		_ = proto.Size(&submit)
		_ = proto.Size(&report)
	})
}
