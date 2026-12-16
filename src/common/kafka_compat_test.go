package common

import (
	"context"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kfake"
	"github.com/twmb/franz-go/pkg/kgo"
)

func TestKafkaOffsetPolicies(t *testing.T) {
	cluster := kfake.MustCluster(kfake.NumBrokers(1), kfake.SeedTopics(1, "events"))
	defer cluster.Close()
	for _, policy := range []string{"", "earliest", "none", "latest"} {
		t.Run("reset="+policy, func(t *testing.T) {
			c, err := NewKafkaConsumer(cluster.ListenAddrs(), "group", "events", KafkaCompressionNone, nil, nil, policy, "", func(context.Context, map[string]interface{}) bool { return true })
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			want := kgo.NewOffset().AtStart()
			if policy == "latest" {
				want = kgo.NewOffset().AtEnd()
			}
			start, reset := c.Client.OptValue(kgo.ConsumeStartOffset), c.Client.OptValue(kgo.ConsumeResetOffset)
			if start != want || reset != want {
				t.Fatalf("start=%v reset=%v, want both %v", start, reset, want)
			}
		})
	}
}

// Exercise HUB's producer, group commits and shutdown over the Kafka protocol.
func TestKafkaShutdownAndResume(t *testing.T) {
	const topic = "events"
	cluster := kfake.MustCluster(kfake.NumBrokers(1), kfake.SeedTopics(1, topic))
	defer cluster.Close()
	brokers := cluster.ListenAddrs()
	roundTrip := func(id string, wantOffset int64) {
		t.Helper()
		queue := make(chan map[string]interface{}, 1)
		p, err := NewKafkaProducer(brokers, topic, KafkaCompressionLz4, nil, queue, "id", nil, time.Second, true)
		if err != nil {
			t.Fatal(err)
		}
		if got := p.Client.OptValue(kgo.MaxBufferedRecords); got != int64(10_000) {
			t.Errorf("unexpected producer buffer limit: %v", got)
		}
		queue <- map[string]interface{}{"id": id}
		if err := p.CloseAndFlush(); err != nil {
			t.Fatal(err)
		}

		received := make(chan any, 2)
		c, err := NewKafkaConsumer(brokers, "resume", topic, KafkaCompressionNone, nil, nil, "none", "RangeAndCooperativeSticky", func(ctx context.Context, msg map[string]interface{}) bool {
			select {
			case received <- msg["id"]:
				return true
			case <-ctx.Done():
				return false
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		select {
		case got := <-received:
			if got != id {
				t.Fatalf("received %v, want %s", got, id)
			}
		case <-ctx.Done():
			t.Fatal("timed out receiving record")
		}
		for c.Client.CommittedOffsets()[topic][0].Offset != wantOffset {
			select {
			case <-ctx.Done():
				t.Fatalf("expected committed offset %d, got %v", wantOffset, c.Client.CommittedOffsets())
			case <-time.After(10 * time.Millisecond):
			}
		}
	}
	roundTrip("first", 1)
	roundTrip("second", 2)
}
