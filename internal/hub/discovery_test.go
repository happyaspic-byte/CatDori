package hub

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/happyaspic-byte/CatDori/internal/omp"
	"github.com/happyaspic-byte/CatDori/internal/worker"
)

func TestDiscoveryBackpressure(t *testing.T) {
	h := newTestHub(t)
	remote := h.submit(t, "workers", map[string]string{"host": "builder", "name": "build", "root": "/work"}).(Worker)
	load := func(id string) (n node) {
		h.test(t, func(q *transaction) { n = must[node](q, "worker", id) })
		return n
	}
	h.inspections = make(chan struct{}, 1)
	probes, inspections := 0, 0
	h.transport.probe = func(_ context.Context, target worker.Target) (worker.HostInfo, error) {
		probes++
		return worker.HostInfo{Identity: "worker-" + target.Host, CPUs: 2, FreeMB: 1000}, nil
	}
	h.transport.inspect = func(_ context.Context, target worker.Target, _ string) (omp.Capabilities, error) {
		inspections++
		if target.Identity != "worker-builder" {
			t.Fatal("catalog not bound to the probed worker")
		}
		if inspections == 1 {
			return omp.Capabilities{}, errors.New("unavailable")
		}
		return omp.Capabilities{Version: omp.TestedVersion}, nil
	}
	ctx := t.Context()
	h.inspections <- struct{}{}
	check(t, h.probe(ctx, load(remote.ID)))
	if probes != 0 || inspections != 0 || load(remote.ID).UpdatedAt != "" {
		t.Fatal("deferred catalog consumed a probe or recorded an unverified sample")
	}
	warm := load("local")
	warm.OMPVersion = omp.TestedVersion
	warm.Inspected = h.clock()
	check(t, h.probe(ctx, warm))
	if probes != 1 || inspections != 0 || load("local").AvailableMB != 1000 {
		t.Fatal("routine resource sample blocked by an unrelated catalog refresh")
	}
	<-h.inspections
	check(t, h.probe(ctx, load(remote.ID)))
	failed := load(remote.ID)
	if len(h.inspections) != 0 || failed.Error == "" || failed.OMPVersion != "" {
		t.Fatal("failed probe retained the slot or advertised unusable OMP")
	}
	check(t, h.probe(ctx, failed))
	if inspections != 1 {
		t.Fatal("retried before the discovery backoff elapsed")
	}
	then := failed.Inspected
	h.clock = func() time.Time { return then.Add(61 * time.Second) }
	check(t, h.probe(ctx, load(remote.ID)))
	recovered := load(remote.ID)
	if len(h.inspections) != 0 || recovered.Error != "" || recovered.OMPVersion != omp.TestedVersion || inspections != 2 {
		t.Fatal("could not discover the worker after the interrupted probe")
	}
}
