package hub

import (
	"encoding/json"
	"fmt"
	"testing"
)

// Responses include JSON encoding. The fixture excludes network overhead,
// external providers and background duty cycles. The transaction is real WAL.
func BenchmarkHubQueries(b *testing.B) {
	h := newTestHub(b)
	p := h.project(b)
	h.online(b)
	h.test(b, func(q *transaction) {
		for i := range 500 {
			key := fmt.Sprint(i)
			at := stamp(q.now)
			t := Task{ID: key, Input: Input{ProjectID: p.ID, Kind: "question", Prompt: "Read the project files and summarize changes.", Title: "Summary " + key}, Status: Completed, Progress: 100, CreatedAt: at, UpdatedAt: at, FinishedAt: at}
			q.put("task", key, p.ID, t)
			q.put("agent", key, key, Agent{ID: key, SessionID: key, TaskID: key, Status: Completed, Progress: 100, UpdatedAt: at})
			q.put("session", key, key, Session{ID: key, ProjectID: p.ID, TaskID: key, WorkerID: "local", Status: Completed, UpdatedAt: at})
			q.log("info", "task.completed", key, "Completed")
			for _, suffix := range []string{"a", "b"} {
				q.put("usage", key+suffix, key, Usage{ID: key + suffix, SessionID: key, TaskID: key, ProjectID: p.ID, WorkerID: "local", CreatedAt: at, Input: 200, Output: 25, Total: 225})
			}
		}
	})
	for _, resource := range []string{"health", "workers", "tasks", "snapshot"} {
		b.Run(resource, func(b *testing.B) {
			b.ReportAllocs()
			var size int
			for b.Loop() {
				value, err := h.query(b.Context(), admin, resource, "", "")
				if err != nil {
					b.Fatal(err)
				}
				data, err := json.Marshal(value)
				if err != nil {
					b.Fatal(err)
				}
				size = len(data)
			}
			b.ReportMetric(float64(size), "response-bytes")
		})
	}
}

func BenchmarkTaskAdmission(b *testing.B) {
	h := newTestHub(b)
	p := h.project(b)
	h.online(b)
	body, _ := json.Marshal(Input{ProjectID: p.ID, Kind: "question", Prompt: "Review documentation", Priority: 50})
	b.ReportAllocs()
	for b.Loop() {
		_, err := h.mutate(b.Context(), operation{user: admin, method: "POST", resource: "tasks", requestID: id(), body: body})
		if err != nil {
			b.Fatal(err)
		}
	}
}
