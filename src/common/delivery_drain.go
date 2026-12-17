package common

import "sync/atomic"

// Producers may complete asynchronous writes while upstream queues are still
// draining. Watch from the start of shutdown, without closing the producer or
// treating unrelated historical failures as shutdown failures.
type deliveryDrain struct {
	draining atomic.Bool
	failed   atomic.Bool
}

func (d *deliveryDrain) BeginDrain() { d.draining.Store(true) }

func (d *deliveryDrain) recordDrainFailure() {
	if d.draining.Load() {
		d.failed.Store(true)
	}
}
