package common

import (
	"AgentSmith-HUB/logger"
	"context"
	"fmt"
	"sync"
	"time"
)

type batchOutput struct {
	stop   chan struct{}
	done   chan struct{}
	cancel context.CancelFunc
	once   sync.Once
	err    error
}

func startBatchOutput(name string, messages <-chan map[string]interface{}, size int, interval time.Duration, send func(context.Context, []map[string]interface{}) error) *batchOutput {
	ctx, cancel := context.WithCancel(context.Background())
	out := &batchOutput{stop: make(chan struct{}), done: make(chan struct{}), cancel: cancel}
	go func() {
		defer close(out.done)
		defer cancel()
		timer := time.NewTimer(interval)
		defer timer.Stop()

		batch := make([]map[string]interface{}, 0, size)
		flush := func() {
			if len(batch) == 0 {
				return
			}
			if err := send(ctx, batch); err != nil {
				logger.Error("Output batch failed", "output", name, "messages", len(batch), "error", err)
				if out.err == nil {
					out.err = err
				}
			}
			clear(batch)
			batch = batch[:0]
		}
		add := func(message map[string]interface{}) {
			batch = append(batch, message)
			if len(batch) >= size {
				flush()
			}
		}

		for {
			select {
			case <-ctx.Done():
				return
			case <-out.stop:
				// The owner has stopped its senders. Flush the messages already accepted.
				for {
					select {
					case <-ctx.Done():
						return
					case message, ok := <-messages:
						if !ok {
							flush()
							return
						}
						add(message)
					default:
						flush()
						return
					}
				}
			case message, ok := <-messages:
				if !ok {
					flush()
					return
				}
				add(message)
				if len(batch) == 0 {
					timer.Reset(interval)
				}
			case <-timer.C:
				flush()
				timer.Reset(interval)
			}
		}
	}()
	return out
}

func (out *batchOutput) close() error {
	out.once.Do(func() { close(out.stop) })
	timer := time.NewTimer(30 * time.Second)
	defer timer.Stop()
	select {
	case <-out.done:
		return out.err
	case <-timer.C:
		out.cancel()
		return fmt.Errorf("timed out flushing output batches")
	}
}
