package common

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/twmb/franz-go/pkg/kgo"
)

func TestKafkaCommitsOnlyAfterPipelineAcceptsFetch(t *testing.T) {
	fetches := kgo.Fetches{{Topics: []kgo.FetchTopic{{Topic: "events", Partitions: []kgo.FetchPartition{
		{Partition: 0, Err: errors.New("partition temporarily unavailable")},
		{Partition: 1, Records: []*kgo.Record{
			{Offset: 10, Value: []byte(`{"id":"first"}`)},
			{Offset: 11, Value: []byte(`{"id":"second"}`)},
		}},
	}}}}}

	t.Run("partial partition failure preserves valid records", func(t *testing.T) {
		var calls []string
		ok := deliverKafkaFetches(context.Background(), fetches, func(_ context.Context, msg map[string]interface{}) bool {
			calls = append(calls, msg["id"].(string))
			return true
		}, func(context.Context) error {
			calls = append(calls, "commit")
			return nil
		})
		if !ok || !reflect.DeepEqual(calls, []string{"first", "second", "commit"}) {
			t.Fatalf("delivered=%v, calls=%v", ok, calls)
		}
	})

	t.Run("interrupted delivery leaves the batch replayable", func(t *testing.T) {
		var calls []string
		ok := deliverKafkaFetches(context.Background(), fetches, func(_ context.Context, msg map[string]interface{}) bool {
			calls = append(calls, msg["id"].(string))
			return msg["id"] == "first"
		}, func(context.Context) error {
			t.Fatal("offsets were committed after a partial delivery")
			return nil
		})
		if ok || !reflect.DeepEqual(calls, []string{"first", "second"}) {
			t.Fatalf("delivered=%v, calls=%v", ok, calls)
		}
	})
}
