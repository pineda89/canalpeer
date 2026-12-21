package main

import "testing"

var zapABA = []zapRow{{"A", "a"}, {"B", "b"}, {"A", "a2"}}

func TestZapStepByPosition(t *testing.T) {
	var z zapContext
	z.set("g", zapABA, 2)
	row, pos, total, ok := z.step("A", 1)
	if !ok || row.ID != "B" || pos != 2 || total != 3 {
		t.Fatalf("got %v %d/%d ok=%v", row, pos, total, ok)
	}
	// From B (index 1) back: A at 0.
	if row, pos, _, ok = z.step("B", -1); !ok || row.ID != "A" || pos != 1 {
		t.Fatalf("back: %v %d ok=%v", row, pos, ok)
	}
}

func TestZapStepUnknownCurrent(t *testing.T) {
	var z zapContext
	z.set("g", zapABA, 0)
	if _, _, _, ok := z.step("C", 1); ok {
		t.Fatal("zapped from a channel outside the context")
	}
	var empty zapContext
	if _, _, _, ok := empty.step("A", 1); ok {
		t.Fatal("zapped without a context")
	}
}

func TestZapNav(t *testing.T) {
	var z zapContext
	if z.nav() != "" {
		t.Fatal("nav without a context")
	}
	z.set("recent", zapABA, 1)
	if got := z.nav(); got != `{"id":"B","node":"recent"}` {
		t.Fatalf("nav %s", got)
	}
	z.keepFor("B")
	if z.nav() == "" {
		t.Fatal("the guide's own channel dropped its context")
	}
	z.keepFor("acestream://other")
	if z.nav() != "" {
		t.Fatal("a link from outside kept the old context")
	}
}
