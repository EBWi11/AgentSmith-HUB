package common

import (
	"context"
	"sync"
)

// PipelineWork counts processing from the channel receive through the downstream
// send. Pausing it leaves the channels connected so upstream can queue or wait.
type PipelineWork struct {
	mu        sync.Mutex
	active    int
	interrupt chan struct{}
	resume    chan struct{}
	idle      chan struct{}
}

func (w *PipelineWork) Enter(stop <-chan struct{}) (interrupt <-chan struct{}, entered bool) {
	for {
		select {
		case <-stop:
			return nil, false
		default:
		}

		w.mu.Lock()
		if w.resume == nil {
			if w.interrupt == nil {
				w.interrupt = make(chan struct{})
			}
			w.active++
			interrupt = w.interrupt
			w.mu.Unlock()
			return interrupt, true
		}
		resume := w.resume
		w.mu.Unlock()

		select {
		case <-resume:
		case <-stop:
			return nil, false
		}
	}
}

func (w *PipelineWork) Leave() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.active--
	if w.active == 0 && w.idle != nil {
		close(w.idle)
		w.idle = nil
	}
}

// Pause waits for active workers to finish and returns the function that resumes
// processing. The caller must serialize calls to Pause for the same runtime.
func (w *PipelineWork) Pause(ctx context.Context) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	w.mu.Lock()
	w.resume = make(chan struct{})
	if w.interrupt != nil {
		close(w.interrupt)
		w.interrupt = nil
	}
	idle := make(chan struct{})
	if w.active == 0 {
		close(idle)
	} else {
		w.idle = idle
	}
	w.mu.Unlock()

	resume := func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.idle = nil
		close(w.resume)
		w.resume = nil
	}

	select {
	case <-idle:
		return resume, nil
	case <-ctx.Done():
		resume()
		return nil, ctx.Err()
	}
}
