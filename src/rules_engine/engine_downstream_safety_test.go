package rules_engine

import (
	"testing"
)

// A downstream channel may already be closed by Project.cleanup() while a
// worker is still draining upstream messages. Recover at the route boundary
// so the worker can finish processing the event.
func TestSendToDownstreamHandlesClosedChannel(t *testing.T) {
	closed := make(chan map[string]interface{}, 1)
	r := &Ruleset{RulesetID: "closed_downstream"}
	r.SetDownstream("PROJECT.p.OUTPUT.out", &closed)
	close(closed)

	defer func() {
		if recovered := recover(); recovered != nil {
			t.Fatalf("sendToDownstream panicked on a closed downstream channel: %v", recovered)
		}
	}()

	r.sendToDownstream(map[string]interface{}{"message": "hello"})
}

// Closing one route must not silence the routes that are still open.
func TestSendToDownstreamSkipsClosedRouteAndKeepsOthers(t *testing.T) {
	closed := make(chan map[string]interface{}, 1)
	open := make(chan map[string]interface{}, 1)
	r := &Ruleset{RulesetID: "mixed_downstream"}
	r.SetDownstream("closed", &closed)
	r.SetDownstream("open", &open)
	close(closed)

	func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				t.Fatalf("sendToDownstream panicked with a mixed downstream set: %v", recovered)
			}
		}()
		r.sendToDownstream(map[string]interface{}{"message": "hello"})
	}()

	select {
	case msg := <-open:
		if msg["message"] != "hello" {
			t.Fatalf("unexpected message forwarded to the open route: %v", msg)
		}
	default:
		t.Fatal("open downstream route received no message")
	}
}

// Normal delivery semantics must not change.
func TestSendToDownstreamDeliversToOpenChannels(t *testing.T) {
	first := make(chan map[string]interface{}, 1)
	second := make(chan map[string]interface{}, 1)
	r := &Ruleset{RulesetID: "open_downstream"}
	r.SetDownstream("first", &first)
	r.SetDownstream("second", &second)

	r.sendToDownstream(map[string]interface{}{"message": "payload"})

	for name, ch := range map[string]chan map[string]interface{}{"first": first, "second": second} {
		select {
		case msg := <-ch:
			if msg["message"] != "payload" {
				t.Fatalf("%s received unexpected message: %v", name, msg)
			}
		default:
			t.Fatalf("%s received no message", name)
		}
	}
}
