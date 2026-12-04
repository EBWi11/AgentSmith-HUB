package output

import (
	"AgentSmith-HUB/common"
	"testing"
	"time"
)

func TestOutputStopDrainsBridgeBeforeClosingProducerQueue(t *testing.T) {
	incoming := make(chan map[string]interface{}, 3)
	messages := make(chan map[string]interface{})
	out := &Output{
		Id: "drain-test", Status: common.StatusRunning,
		UpStream: map[string]*chan map[string]interface{}{"in": &incoming},
	}
	out.startProducerBridge(messages, "test", false)
	for i := range 3 {
		incoming <- map[string]interface{}{"order": i}
	}
	stopped := make(chan error, 1)
	go func() { stopped <- out.Stop() }()

	deadline := time.After(2 * time.Second)
	for i := range 3 {
		select {
		case msg, ok := <-messages:
			if !ok || msg["order"] != i {
				t.Fatalf("unexpected output before stop: %#v", msg)
			}
		case <-deadline:
			t.Fatal("output stopped before forwarding its queue")
		}
	}
	select {
	case err := <-stopped:
		if err != nil {
			t.Fatal(err)
		}
	case <-deadline:
		t.Fatal("output did not stop")
	}
	if _, open := <-messages; open {
		t.Fatal("producer queue is still open")
	}
}
