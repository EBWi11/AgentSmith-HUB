package common

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
)

type bufferedKafkaSink struct {
	records                []*kgo.Record
	callbacks              []func(*kgo.Record, error)
	flushCount, closeCount int
	deliveryErr            error
}

func (s *bufferedKafkaSink) Produce(_ context.Context, r *kgo.Record, cb func(*kgo.Record, error)) {
	s.records = append(s.records, r)
	s.callbacks = append(s.callbacks, cb)
}

func (s *bufferedKafkaSink) Flush(ctx context.Context) error {
	s.flushCount++
	for i, cb := range s.callbacks {
		cb(s.records[i], s.deliveryErr)
	}
	return ctx.Err()
}

func (s *bufferedKafkaSink) Close() { s.closeCount++ }

func TestKafkaShutdownDrainsBeforeFlush(t *testing.T) {
	for _, tc := range []struct {
		closed bool
		err    error
	}{{true, nil}, {false, nil}, {true, errors.New("delivery failed")}} {
		p := &KafkaProducer{MsgChan: make(chan map[string]interface{}, 32), Topic: "test", stopChan: make(chan struct{}), done: make(chan struct{})}
		for i := 0; i < cap(p.MsgChan); i++ {
			p.MsgChan <- map[string]interface{}{"id": i}
		}
		if tc.closed {
			close(p.MsgChan)
		}
		s := &bufferedKafkaSink{deliveryErr: tc.err}
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		go p.run(s)
		err := p.closeWith(ctx, s)
		cancel()
		if (err == nil) != (tc.err == nil) || len(s.records) != cap(p.MsgChan) || s.flushCount != 1 || s.closeCount != 1 {
			t.Fatalf("closed=%t: records=%d flushes=%d closes=%d err=%v", tc.closed, len(s.records), s.flushCount, s.closeCount, err)
		}
		if p.closeWith(ctx, s) != err || s.closeCount != 1 {
			t.Fatal("close was not idempotent")
		}
	}
}

func TestShutdownDetectsDeliveryFailuresBeforeProducerClose(t *testing.T) {
	for _, duringDrain := range []bool{false, true} {
		k := &KafkaProducer{stopChan: make(chan struct{}), done: make(chan struct{})}
		close(k.done)
		s := &AliyunSLSProducer{stopChan: make(chan struct{})}
		if duringDrain {
			k.BeginDrain()
			s.BeginDrain()
		}
		k.recordFailure(errors.New("delivery rejected"))
		s.Fail(nil)
		k.BeginDrain()
		s.BeginDrain()
		if err := k.closeWith(t.Context(), &bufferedKafkaSink{}); (err != nil) != duringDrain {
			t.Errorf("Kafka duringDrain=%t: %v", duringDrain, err)
		}
		if err := s.CloseAndFlush(); (err != nil) != duringDrain {
			t.Errorf("SLS duringDrain=%t: %v", duringDrain, err)
		}
	}
}
