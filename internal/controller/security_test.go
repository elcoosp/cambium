package controller

import (
	"testing"

	cambiumv1 "github.com/elcoosp/cambium/api/cambium/v1"
	"github.com/elcoosp/cambium/internal/model"
)

func TestClusterFromProtoRejectsNegativeValues(t *testing.T) {
	negRes := &cambiumv1.Resources{MilliCpu: -1, MemBytes: 1}
	cases := []struct {
		name string
		req  *cambiumv1.PlaceRequest
	}{
		{"negative layer bytes", &cambiumv1.PlaceRequest{Layers: []*cambiumv1.Layer{{Id: make([]byte, 32), Bytes: -1}}}},
		{"negative host capacity", &cambiumv1.PlaceRequest{Hosts: []*cambiumv1.Host{{Id: 1, Capacity: negRes}}}},
		{"negative host free", &cambiumv1.PlaceRequest{Hosts: []*cambiumv1.Host{{Id: 1, Free: negRes}}}},
		{"negative host running", &cambiumv1.PlaceRequest{Hosts: []*cambiumv1.Host{{Id: 1, Running: -1}}}},
		{"negative sandbox demand", &cambiumv1.PlaceRequest{Batch: []*cambiumv1.Sandbox{{Id: 1, Demand: negRes}}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, err := clusterFromProto(tc.req); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
	good := &cambiumv1.PlaceRequest{
		Hosts: []*cambiumv1.Host{{Id: 1, Capacity: &cambiumv1.Resources{MilliCpu: 100, MemBytes: 100}, Free: &cambiumv1.Resources{MilliCpu: 100, MemBytes: 100}}},
		Batch: []*cambiumv1.Sandbox{{Id: 1, Demand: &cambiumv1.Resources{MilliCpu: 10, MemBytes: 10}}},
	}
	if _, _, err := clusterFromProto(good); err != nil {
		t.Fatalf("valid request rejected: %v", err)
	}
}

func TestReportStateRejectsNegativeDemand(t *testing.T) {
	ctrl, err := New(Options{})
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = ctrl.ReportState(ExecutorReport{
		ExecutorID: 1,
		Running: []ReportedSandbox{{
			SandboxID: 1,
			Demand:    model.Resources{MilliCPU: -1},
		}},
	})
	if err == nil {
		t.Fatal("negative reported demand accepted")
	}
}
