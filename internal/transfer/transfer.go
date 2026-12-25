// Package transfer moves layer blobs over a throttled wire and retries on
// source failure: another holder first, then the origin store. The token
// bucket uses an injected clock so throttling is deterministic in tests.
package transfer

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"math"
	"sync"
	"time"

	"github.com/elcoosp/cambium/internal/clock"
	"github.com/elcoosp/cambium/pkg/cambium/v1/model"
)

// Sentinel errors returned by Fetch.
var (
	// ErrNoSource is returned when no holder and not the origin supplied the layer.
	ErrNoSource = errors.New("transfer: no source could supply layer")
	// ErrChecksumMismatch marks a corrupted or truncated stream; Fetch retries
	// another source before failing.
	ErrChecksumMismatch = errors.New("transfer: layer checksum mismatch")
	// ErrLayerTooLarge is returned when a source streams more than the
	// fetcher's MaxBytes, bounding memory used by one fetch.
	ErrLayerTooLarge = errors.New("transfer: layer exceeds max bytes")
)

// DefaultChunkBytes is the read/write unit throttled by the token bucket.
const DefaultChunkBytes = 32 * 1024

// DefaultMaxBytes bounds the size of a single fetched layer when
// Fetcher.MaxBytes is zero.
const DefaultMaxBytes int64 = 1 << 30

// Bucket is a byte token bucket. A rate of zero or less disables throttling.
type Bucket struct {
	mu     sync.Mutex
	rate   float64
	burst  float64
	tokens float64
	last   time.Time
	clk    clock.Clock
}

// NewBucket returns a token bucket refilling at rateBytesPerSec with a burst
// of burstBytes and starting full. Nil clock uses clock.Real{}.
func NewBucket(rateBytesPerSec, burstBytes int64, clk clock.Clock) *Bucket {
	if clk == nil {
		clk = clock.Real{}
	}
	if burstBytes <= 0 {
		burstBytes = rateBytesPerSec
	}
	if burstBytes <= 0 {
		burstBytes = DefaultChunkBytes
	}
	return &Bucket{
		rate:   float64(rateBytesPerSec),
		burst:  float64(burstBytes),
		tokens: float64(burstBytes),
		last:   clk.Now(),
		clk:    clk,
	}
}

// Wait blocks until n bytes of budget are available or ctx is done.
func (b *Bucket) Wait(ctx context.Context, n int64) error {
	if n <= 0 {
		return ctx.Err()
	}
	if b.rate <= 0 {
		return ctx.Err()
	}
	for n > 0 {
		chunk := n
		if float64(chunk) > b.burst {
			chunk = int64(b.burst)
		}
		if err := b.waitChunk(ctx, chunk); err != nil {
			return err
		}
		n -= chunk
	}
	return nil
}

func (b *Bucket) waitChunk(ctx context.Context, n int64) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		b.mu.Lock()
		now := b.clk.Now()
		if elapsed := now.Sub(b.last); elapsed > 0 {
			b.tokens = math.Min(b.burst, b.tokens+elapsed.Seconds()*b.rate)
			b.last = now
		}
		if b.tokens >= float64(n) {
			b.tokens -= float64(n)
			b.mu.Unlock()
			return nil
		}
		deficit := float64(n) - b.tokens
		waitDur := time.Duration(deficit / b.rate * float64(time.Second))
		if waitDur <= 0 {
			waitDur = time.Nanosecond
		}
		b.mu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-b.clk.After(waitDur):
		}
	}
}

// Holder can open a layer stream. It may fail mid-stream to simulate a dying
// peer source.
type Holder interface {
	Name() string
	Open(ctx context.Context, id model.LayerID) (io.ReadCloser, error)
}

// FetchResult reports the fetched layer and where it came from.
type FetchResult struct {
	Data     []byte
	Source   string
	Attempts int
}

// Fetcher downloads layers over an optionally throttled wire.
type Fetcher struct {
	// Bucket throttles bytes transferred; nil means unlimited.
	Bucket *Bucket
	// ChunkBytes bounds each throttled read (default DefaultChunkBytes).
	ChunkBytes int
	// MaxBytes bounds the total bytes accepted from one source (default
	// DefaultMaxBytes; negative means unlimited).
	MaxBytes int64
}

// Fetch tries each holder in order, then origin. A source that fails to open,
// dies mid-stream, or yields bytes whose SHA-256 differs from id is abandoned
// and the next source is tried.
func (f *Fetcher) Fetch(ctx context.Context, id model.LayerID, holders []Holder, origin Holder) (FetchResult, error) {
	chunk := f.ChunkBytes
	if chunk <= 0 {
		chunk = DefaultChunkBytes
	}
	maxBytes := f.MaxBytes
	if maxBytes == 0 {
		maxBytes = DefaultMaxBytes
	} else if maxBytes < 0 {
		maxBytes = 0
	}
	sources := make([]Holder, 0, len(holders)+1)
	for _, h := range holders {
		if h != nil {
			sources = append(sources, h)
		}
	}
	if origin != nil {
		sources = append(sources, origin)
	}
	var lastErr error
	attempts := 0
	for _, src := range sources {
		if err := ctx.Err(); err != nil {
			return FetchResult{}, err
		}
		attempts++
		data, err := f.fetchOne(ctx, id, src, chunk, maxBytes)
		if err == nil {
			return FetchResult{Data: data, Source: src.Name(), Attempts: attempts}, nil
		}
		lastErr = fmt.Errorf("%s: %w", src.Name(), err)
	}
	if lastErr == nil {
		lastErr = errors.New("no sources")
	}
	return FetchResult{Attempts: attempts}, fmt.Errorf("%w: %w", ErrNoSource, lastErr)
}

func (f *Fetcher) fetchOne(ctx context.Context, id model.LayerID, src Holder, chunk int, maxBytes int64) ([]byte, error) {
	rc, err := src.Open(ctx, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rc.Close() }()

	buf := make([]byte, chunk)
	out := make([]byte, 0, chunk)
	hasher := sha256.New()
	for {
		n, readErr := rc.Read(buf)
		if n > 0 {
			if maxBytes > 0 && int64(len(out)) > maxBytes-int64(n) {
				return nil, fmt.Errorf("%w: limit %d", ErrLayerTooLarge, maxBytes)
			}
			if f.Bucket != nil {
				if err := f.Bucket.Wait(ctx, int64(n)); err != nil {
					return nil, err
				}
			}
			_, _ = hasher.Write(buf[:n])
			out = append(out, buf[:n]...)
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return nil, fmt.Errorf("read: %w", readErr)
		}
	}
	var sum model.LayerID
	copy(sum[:], hasher.Sum(nil))
	if sum != id {
		return nil, fmt.Errorf("%w: got %x want %x", ErrChecksumMismatch, sum, id)
	}
	return out, nil
}
