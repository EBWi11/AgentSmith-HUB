package common

import (
	"context"
	"sync/atomic"
)

// TestPipeline tracks messages from enqueue through processing in a private test project.
// A worker accounts for downstream messages before marking its own message done.
type TestPipeline struct {
	pending atomic.Int64
	idle    chan struct{}
}

func NewTestPipeline() *TestPipeline {
	return &TestPipeline{idle: make(chan struct{}, 1)}
}

func (p *TestPipeline) Add() {
	p.pending.Add(1)
}

func (p *TestPipeline) Done() {
	if p.pending.Add(-1) == 0 {
		select {
		case p.idle <- struct{}{}:
		default:
		}
	}
}

func (p *TestPipeline) Pending() bool {
	return p.pending.Load() != 0
}

func (p *TestPipeline) Wait(ctx context.Context) bool {
	for p.Pending() {
		select {
		case <-ctx.Done():
			return false
		case <-p.idle:
		}
	}
	return ctx.Err() == nil
}
