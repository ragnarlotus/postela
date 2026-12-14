package imap

import (
	"maps"
	"sync"
	"testing"
)

func TestCapabilityCache(t *testing.T) {
	var cache CapabilityCache
	if len(cache.Snapshot()) != 0 || cache.RemoveUnsupported("MOVE") {
		t.Fatal("empty capability cache contains capabilities")
	}
	initial := map[string]bool{"NOTIFY":true, "CONDSTORE":true, "ENABLE":true, "MOVE":true, "SORT":true}
	if !cache.Update(initial) {
		t.Fatal("initial authenticated capability set not recorded")
	}
	if cache.Update(initial) {
		t.Fatal("unchanged capability set reported as changed")
	}
	initial["MOVE"] = false
	snapshot := cache.Snapshot()
	if !snapshot["MOVE"] {
		t.Fatal("caller mutated the cache through update input")
	}
	delete(snapshot, "SORT")
	if !cache.Snapshot()["SORT"] {
		t.Fatal("caller mutated the cache through snapshot")
	}
	if !cache.RemoveUnsupported("move") || cache.RemoveUnsupported("MOVE") || cache.Snapshot()["MOVE"] {
		t.Fatal("capability removal was not case-insensitive or idempotent")
	}
	next := map[string]bool{"NOTIFY":true, "CONDSTORE":true, "ENABLE":true, "UIDPLUS":true, "SORT":false}
	if !cache.Update(next) {
		t.Fatal("subsequent authenticated capability changes were ignored")
	}
	want := map[string]bool{"NOTIFY":true, "CONDSTORE":true, "ENABLE":true, "UIDPLUS":true}
	if !maps.Equal(cache.Snapshot(), want) {
		t.Fatal("new capability snapshot did not replace previous set")
	}
	var other CapabilityCache
	if len(other.Snapshot()) != 0 {
		t.Fatal("another account inherited capabilities")
	}
	if !cache.Update(map[string]bool{"NOTIFY":true, "CONDSTORE":true, "ENABLE":true, "MOVE":true}) ||
		!cache.Snapshot()["MOVE"] {
		t.Fatal("fresh authenticated advertisement did not restore capability")
	}
}

func TestCapabilityCacheConcurrentAccess(t *testing.T) {
	var cache CapabilityCache
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			switch i%3 {
			case 0:
				cache.Update(map[string]bool{"NOTIFY":true, "MOVE":true})
			case 1:
				cache.RemoveUnsupported("MOVE")
			case 2:
				delete(cache.Snapshot(), "NOTIFY")
			}
		}(i)
	}
	wg.Wait()
	if !cache.Snapshot()["NOTIFY"] {
		t.Fatal("concurrent snapshots or removal lost unrelated capability")
	}
}

func TestValidateRequiredCapabilitiesMissingConnection(t *testing.T) {
	if err := ValidateRequiredCapabilities(nil); err == nil {
		t.Fatal("missing connection accepted")
	}
}
