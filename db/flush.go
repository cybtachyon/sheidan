package db

import (
	"context"
	"errors"
	"time"

	"github.com/cybtachyon/sheidan/bus"
	"github.com/cybtachyon/sheidan/ecs"
)

// DefaultFlushBatch is the number of dirty messages fetched per
// poll when FlusherConfig.Batch is unset.
const DefaultFlushBatch = 100

// DefaultFetchTimeout bounds one Fetch poll when
// FlusherConfig.FetchTimeout is unset. The loop retries after a
// quiet poll, so this is a poll interval, not a failure.
const DefaultFetchTimeout = time.Second

// DefaultRetryDelay pauses the loop after a batch fails to apply
// so a down database does not turn into a NAK hot loop.
const DefaultRetryDelay = 100 * time.Millisecond

// FlusherConfig configures a Flusher. Zero values select the
// defaults named by each field.
type FlusherConfig struct {
	// Batch is the maximum number of messages per Fetch and the
	// size of one Upsert call. Unset means DefaultFlushBatch.
	Batch int
	// FetchTimeout bounds one Fetch poll. Unset means
	// DefaultFetchTimeout.
	FetchTimeout time.Duration
	// RetryDelay pauses after a failed Upsert before polling
	// again. Unset means DefaultRetryDelay.
	RetryDelay time.Duration
}

// Normalized returns cfg with defaults applied.
func (c FlusherConfig) Normalized() FlusherConfig {
	if c.Batch <= 0 {
		c.Batch = DefaultFlushBatch
	}
	if c.FetchTimeout <= 0 {
		c.FetchTimeout = DefaultFetchTimeout
	}
	if c.RetryDelay <= 0 {
		c.RetryDelay = DefaultRetryDelay
	}
	return c
}

// Flusher is the pull-consumer half of the dirty pipeline: it
// fetches DirtyStream messages, applies them to the repository
// in one Upsert call per fetched batch, and ACKs each message
// only after the Upsert commits. A failed Upsert NAKs the batch
// for redelivery; an undecodable message is poison and is
// Term'd. One Flusher runs one goroutine via Run.
type Flusher struct {
	stream bus.DirtyStream
	repo   *Repository
	cfg    FlusherConfig
}

// NewFlusher returns a Flusher over stream writing to repo.
func NewFlusher(stream bus.DirtyStream, repo *Repository, cfg FlusherConfig) *Flusher {
	return &Flusher{stream: stream, repo: repo, cfg: cfg.Normalized()}
}

// Run polls the stream until ctx is done, returning ctx.Err().
// Run it in a goroutine and close the stream when it exits.
func (f *Flusher) Run(ctx context.Context) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		fetchCtx, cancel := context.WithTimeout(ctx, f.cfg.FetchTimeout)
		msgs, err := f.stream.Fetch(fetchCtx, f.cfg.Batch)
		cancel()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil && !errors.Is(err, context.DeadlineExceeded) {
			// Fetch reports a quiet poll timeout as
			// DeadlineExceeded; anything else is a stream
			// fault worth surfacing.
			return err
		}
		if len(msgs) == 0 {
			continue
		}
		if f.applyBatch(ctx, msgs) {
			return ctx.Err()
		}
	}
}

// applyBatch decodes and applies one fetched batch. It returns
// true when ctx ended while handling the batch and Run should
// exit.
func (f *Flusher) applyBatch(ctx context.Context, msgs []*bus.DirtyMessage) bool {
	pending := make([]pendingMessage, 0, len(msgs))
	for _, m := range msgs {
		rec, err := DecodeDirtyRecord(m.Data())
		if err != nil {
			// Poison: this payload can never apply. Drop it
			// permanently instead of redelivering forever.
			_ = m.Term()
			continue
		}
		pending = append(pending, pendingMessage{msg: m, rec: rec})
	}
	if len(pending) == 0 {
		return false
	}
	recs := make([]ecs.DirtyRecord, len(pending))
	for i, p := range pending {
		recs[i] = p.rec
	}
	if err := f.repo.Upsert(recs); err != nil {
		// Nothing committed: redeliver the whole batch.
		for _, p := range pending {
			_ = p.msg.Nak()
		}
		select {
		case <-ctx.Done():
			return true
		case <-time.After(f.cfg.RetryDelay):
		}
		return false
	}
	// Committed: ACK only now, one by one. An ACK failure leaves
	// the message for redelivery, and the upsert is idempotent.
	for _, p := range pending {
		_ = p.msg.Ack()
	}
	return false
}

// pendingMessage pairs a decoded record with the stream message
// that carried it.
type pendingMessage struct {
	msg *bus.DirtyMessage
	rec ecs.DirtyRecord
}
