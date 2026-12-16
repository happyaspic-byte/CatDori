package omp

import (
	"context"
	"errors"
	"testing"
)

func TestCandidateFinalAggregateIncludesFailedEvent(t *testing.T) {
	tr, events := collectingTurn()
	delta := Usage{Input: 10, Output: 10, Total: 20, CostUSD: 0.5, CostKnown: true}
	if err := tr.addUsage("test/local", "", delta); err != nil {
		t.Fatal(err)
	}
	tr.emit = func(Event) error { return context.Canceled }
	err := tr.addUsage("test/local", "", delta)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected interrupted journal, got %v", err)
	}
	t.Logf("persisted events=%d, first event usage=%+v, aggregate=%+v", len(*events), (*events)[0].Usage, tr.result.Usage)
	if tr.result.Usage.Total != 40 || tr.result.Usage.CostUSD != 1 || len(*events) != 1 {
		t.Fatalf("different aggregate now present")
	}
}
