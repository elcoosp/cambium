package transfer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"math/rand"
	"testing"
	"time"

	googoleak "go.uber.org/goleak"

	"github.com/elcoosp/cambium/internal/clock"
	"github.com/elcoosp/cambium/pkg/cambium/v1/model"
)

func TestMain(m *testing.M) {
	googoleak.VerifyTestMain(m)
}

type staticHolder struct {
	name      string
	data      []byte
	failAfter int
	failErr   error
	openErr   error
}

func (h staticHolder) Name() string { return h.name }

func (h staticHolder) Open(_ context.Context, _ model.LayerID) (io.ReadCloser, error) {
	if h.openErr != nil {
		return nil, h.openErr
	}
	if h.failAfter > 0 {
		return &flakyReader{data: h.data, failAfter: h.failAfter, failErr: h.failErr}, nil
	}
	return io.NopCloser(bytes.NewReader(h.data)), nil
}

type flakyReader struct {
	data      []byte
	pos       int
	failAfter int
	failErr   error
}

func (r *flakyReader) Read(p []byte) (int, error) {
	if r.pos >= r.failAfter {
		if r.failErr == nil {
			return 0, io.ErrUnexpectedEOF
		}
		return 0, r.failErr
	}
	end := min(r.failAfter, len(r.data))
	n := copy(p, r.data[r.pos:end])
	r.pos += n
	return n, nil
}

func (r *flakyReader) Close() error { return nil }

func layerDigest(data []byte) model.LayerID {
	return model.LayerID(sha256.Sum256(data))
}

func TestFetchFallsBackToAnotherHolderThenOriginSeeded(t *testing.T) {
	ctx := context.Background()
	for seed := int64(1); seed <= 20; seed++ {
		rng := rand.New(rand.NewSource(seed))
		data := make([]byte, 256+rng.Intn(1024))
		if _, err := rng.Read(data); err != nil {
			t.Fatalf("seed %d: read random: %v", seed, err)
		}
		id := layerDigest(data)
		failAfter := 1 + rng.Intn(len(data)-1)

		dyingA := staticHolder{name: "peer-a", data: data, failAfter: failAfter, failErr: io.ErrUnexpectedEOF}
		good := staticHolder{name: "peer-b", data: data}
		origin := staticHolder{name: "origin", data: data}

		res, err := (&Fetcher{}).Fetch(ctx, id, []Holder{dyingA, good}, origin)
		if err != nil {
			t.Fatalf("seed %d: fallback to peer-b: %v", seed, err)
		}
		if res.Source != "peer-b" || res.Attempts != 2 || !bytes.Equal(res.Data, data) {
			t.Fatalf("seed %d: got source=%q attempts=%d len=%d", seed, res.Source, res.Attempts, len(res.Data))
		}

		dyingB := staticHolder{name: "peer-b", data: data, failAfter: failAfter, failErr: io.ErrUnexpectedEOF}
		res, err = (&Fetcher{}).Fetch(ctx, id, []Holder{dyingA, dyingB}, origin)
		if err != nil {
			t.Fatalf("seed %d: fallback to origin: %v", seed, err)
		}
		if res.Source != "origin" || res.Attempts != 3 || !bytes.Equal(res.Data, data) {
			t.Fatalf("seed %d: got source=%q attempts=%d", seed, res.Source, res.Attempts)
		}

		dyingOrigin := staticHolder{name: "origin", data: data, failAfter: failAfter, failErr: io.ErrUnexpectedEOF}
		if _, err := (&Fetcher{}).Fetch(ctx, id, []Holder{dyingA, dyingB}, dyingOrigin); !errors.Is(err, ErrNoSource) {
			t.Fatalf("seed %d: all-dead fetch = %v, want ErrNoSource", seed, err)
		}
	}
}

func TestFetchRejectsCorruptStreamAndFallsBack(t *testing.T) {
	ctx := context.Background()
	data := []byte("the-real-layer-bytes")
	id := layerDigest(data)
	corrupt := append([]byte(nil), data...)
	corrupt[0] ^= 0xff
	bad := staticHolder{name: "peer-bad", data: corrupt}
	opening := staticHolder{name: "peer-down", openErr: errors.New("connection refused")}
	origin := staticHolder{name: "origin", data: data}

	res, err := (&Fetcher{}).Fetch(ctx, id, []Holder{opening, bad}, origin)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if res.Source != "origin" || res.Attempts != 3 {
		t.Fatalf("source=%q attempts=%d, want origin/3", res.Source, res.Attempts)
	}
	if !bytes.Equal(res.Data, data) {
		t.Fatalf("data = %q, want %q", res.Data, data)
	}
}

func TestFetchThrottledWithInjectedClock(t *testing.T) {
	data := bytes.Repeat([]byte("x"), 200)
	id := layerDigest(data)
	clk := clock.NewFake(time.Unix(0, 0))
	bucket := NewBucket(100, 100, clk)
	fetcher := &Fetcher{Bucket: bucket, ChunkBytes: 50}
	holder := staticHolder{name: "peer-a", data: data}

	type result struct {
		res FetchResult
		err error
	}
	done := make(chan result, 1)
	go func() {
		res, err := fetcher.Fetch(context.Background(), id, []Holder{holder}, nil)
		done <- result{res: res, err: err}
	}()

	deadline := time.Now().Add(2 * time.Second)
	for clk.PendingTimers() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if clk.PendingTimers() == 0 {
		t.Fatal("fetch was not throttled: no timer waiting on the injected clock")
	}
	select {
	case got := <-done:
		t.Fatalf("fetch completed before the clock advanced: %+v", got)
	default:
	}
	clk.Advance(time.Second)
	select {
	case got := <-done:
		if got.err != nil {
			t.Fatalf("Fetch: %v", got.err)
		}
		if got.res.Source != "peer-a" || !bytes.Equal(got.res.Data, data) {
			t.Fatalf("result = %+v", got.res)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("fetch did not complete after clock advance")
	}
}

func TestBucketWaitSplitsAboveBurst(t *testing.T) {
	clk := clock.NewFake(time.Unix(0, 0))
	b := NewBucket(10, 10, clk)
	done := make(chan error, 1)
	go func() {
		done <- b.Wait(context.Background(), 25)
	}()
	// The first 10 bytes come from the initial burst; the remaining 15 need
	// two refill waits at 10 B/s. Each advance releases one wait.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("Wait: %v", err)
			}
			return
		default:
		}
		if clk.PendingTimers() > 0 {
			clk.Advance(2 * time.Second)
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("Wait did not finish after clock advances")
}

func TestFetchRejectsLayerOverMaxBytes(t *testing.T) {
	data := bytes.Repeat([]byte("x"), 1000)
	id := layerDigest(data)
	f := &Fetcher{MaxBytes: 100}
	_, err := f.Fetch(context.Background(), id, []Holder{staticHolder{name: "peer", data: data}}, nil)
	if !errors.Is(err, ErrLayerTooLarge) {
		t.Fatalf("err = %v, want ErrLayerTooLarge", err)
	}
	if !errors.Is(err, ErrNoSource) {
		t.Fatalf("err = %v, want ErrNoSource wrapper", err)
	}
}
