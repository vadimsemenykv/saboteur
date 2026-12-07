package traffic_test

import (
	"fmt"
	"testing"

	"github.com/vadimsemenykv/saboteur/internal/traffic"
)

func entry(id, path string, fault bool) traffic.Entry {
	e := traffic.Entry{ID: id, Path: path}
	if fault {
		e.FaultApplied = &traffic.FaultDetail{Type: "error"}
	}
	return e
}

func TestRingBufferEviction(t *testing.T) {
	l := traffic.New(3)
	l.Append(entry("1", "/a", false))
	l.Append(entry("2", "/b", false))
	l.Append(entry("3", "/c", false))
	// 4th entry evicts the oldest ("1")
	l.Append(entry("4", "/d", false))

	if l.Len() != 3 {
		t.Fatalf("want 3, got %d", l.Len())
	}
	all := l.List(10, "", false)
	for _, e := range all {
		if e.ID == "1" {
			t.Error("entry 1 should have been evicted")
		}
	}
}

func TestListNewestFirst(t *testing.T) {
	l := traffic.New(10)
	for i := 1; i <= 5; i++ {
		l.Append(entry(fmt.Sprintf("%d", i), "/x", false))
	}
	all := l.List(10, "", false)
	if all[0].ID != "5" {
		t.Errorf("expected newest first, got %s", all[0].ID)
	}
	if all[4].ID != "1" {
		t.Errorf("expected oldest last, got %s", all[4].ID)
	}
}

func TestListLimit(t *testing.T) {
	l := traffic.New(10)
	for i := 0; i < 8; i++ {
		l.Append(entry(fmt.Sprintf("%d", i), "/x", false))
	}
	result := l.List(3, "", false)
	if len(result) != 3 {
		t.Errorf("want 3, got %d", len(result))
	}
}

func TestListPathFilter(t *testing.T) {
	l := traffic.New(10)
	l.Append(entry("1", "/api/pay", false))
	l.Append(entry("2", "/health", false))
	l.Append(entry("3", "/api/orders", false))

	result := l.List(10, "/api", false)
	if len(result) != 2 {
		t.Errorf("want 2, got %d", len(result))
	}
	for _, e := range result {
		if e.Path == "/health" {
			t.Error("/health should be filtered out")
		}
	}
}

func TestListFaultOnly(t *testing.T) {
	l := traffic.New(10)
	l.Append(entry("1", "/x", false))
	l.Append(entry("2", "/x", true))
	l.Append(entry("3", "/x", false))

	result := l.List(10, "", true)
	if len(result) != 1 || result[0].ID != "2" {
		t.Errorf("fault_only should return only faulted entry, got %v", result)
	}
}

func TestClear(t *testing.T) {
	l := traffic.New(10)
	l.Append(entry("1", "/x", false))
	l.Clear()
	if l.Len() != 0 {
		t.Error("log should be empty after Clear")
	}
}

func TestSSEBroadcaster(t *testing.T) {
	b := traffic.NewBroadcaster()
	ch, cancel := b.Subscribe()
	if ch == nil {
		t.Fatal("expected non-nil channel")
	}
	defer cancel()

	e := entry("1", "/x", false)
	b.Publish(e)

	select {
	case got := <-ch:
		if got.ID != "1" {
			t.Errorf("expected id=1, got %s", got.ID)
		}
	default:
		t.Error("expected entry in channel")
	}
}

func TestSSEClientCap(t *testing.T) {
	b := traffic.NewBroadcaster()
	cancels := make([]func(), 0, 10)
	for i := 0; i < 10; i++ {
		ch, cancel := b.Subscribe()
		if ch == nil {
			t.Fatalf("subscribe %d failed unexpectedly", i)
		}
		cancels = append(cancels, cancel)
	}
	// 11th should be rejected.
	ch, _ := b.Subscribe()
	if ch != nil {
		t.Error("11th subscriber should be rejected (cap=10)")
	}
	for _, c := range cancels {
		c()
	}
}
