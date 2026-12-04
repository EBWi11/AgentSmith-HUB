package common

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestESAndClickHouseFlushTailOnShutdown(t *testing.T) {
	for _, sink := range []string{"Elasticsearch", "ClickHouse"} {
		for _, closeInput := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/input-closed=%v", sink, closeInput), func(t *testing.T) {
				bodies := make(chan string, 4)
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					body, err := io.ReadAll(r.Body)
					if err != nil {
						t.Error(err)
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					bodies <- string(body)
					w.Header().Set("X-Elastic-Product", "Elasticsearch")
					w.Header().Set("Content-Type", "application/json")
					fmt.Fprintln(w, `{"errors":false,"items":[]}`)
				}))
				defer server.Close()

				messages := make(chan map[string]interface{}, 4)
				var closeProducer func() error
				if sink == "Elasticsearch" {
					p, err := NewElasticsearchProducer([]string{server.URL}, "events", "v8", messages, 100, time.Hour, nil)
					if err != nil {
						t.Fatal(err)
					}
					closeProducer = p.Close
				} else {
					p, err := NewClickHouseProducer([]string{server.URL}, "default", "events", messages, 100, time.Hour, nil, nil)
					if err != nil {
						t.Fatal(err)
					}
					closeProducer = p.Close
				}

				messages <- map[string]interface{}{"id": 1}
				messages <- map[string]interface{}{"id": 2}
				if closeInput {
					close(messages)
				}
				for range 2 {
					if err := closeProducer(); err != nil {
						t.Fatal(err)
					}
				}
				if len(bodies) != 1 {
					t.Fatalf("got %d requests, want one tail batch", len(bodies))
				}
				body := <-bodies
				if !strings.Contains(body, `{"id":1}`) || !strings.Contains(body, `{"id":2}`) {
					t.Fatalf("tail batch omitted a document: %q", body)
				}
			})
		}
	}
}

func TestElasticsearchBulkItemFailureIsReported(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Elastic-Product", "Elasticsearch")
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintln(w, `{"errors":true,"items":[{"index":{"status":400}}]}`)
	}))
	defer server.Close()
	messages := make(chan map[string]interface{}, 1)
	p, err := NewElasticsearchProducer([]string{server.URL}, "events", "v8", messages, 100, time.Hour, nil)
	if err != nil {
		t.Fatal(err)
	}
	messages <- map[string]interface{}{"id": 1}
	if err := p.Close(); err == nil || !strings.Contains(err.Error(), "rejected documents") {
		t.Fatalf("expected a bulk item error, got %v", err)
	}
}
