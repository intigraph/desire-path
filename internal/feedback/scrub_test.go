package feedback

import (
	"strings"
	"testing"
)

func TestScrubGroupFieldsNeverCopiesSensitiveBytes(t *testing.T) {
	seeds := []string{"SEEDED_SECRET_9471", "node.example.internal", "/home/example/private", "/Users/example/private"}
	for _, seed := range seeds {
		pattern, reason, err := ScrubGroupFields("rejected-call", "attempt "+seed, "denied "+seed)
		if err != nil {
			t.Fatal(err)
		}
		for _, out := range []string{pattern, reason} {
			if strings.Contains(out, seed) || strings.Contains(out, "attempt") || strings.Contains(out, "denied") {
				t.Fatalf("raw input escaped: %q", out)
			}
		}
		if len(pattern) > 512 || len(reason) > 1024 {
			t.Fatal("shape bound exceeded")
		}
	}
}

func TestScrubGroupFieldsDeterminismAndRefusal(t *testing.T) {
	p, r, err := ScrubGroupFields("rejected-call", "example", "scope denied")
	if err != nil {
		t.Fatal(err)
	}
	p2, r2, _ := ScrubGroupFields("rejected-call", "example", "scope denied")
	if p != p2 || r != r2 {
		t.Fatal("unstable grouping")
	}
	p3, _, _ := ScrubGroupFields("missing-command", "example", "")
	if p == p3 {
		t.Fatal("categories collapsed")
	}
	_, r, err = ScrubGroupFields("access-request", "example", "raw local detail")
	if err != nil || r != "" {
		t.Fatal("non-rejection reason published")
	}
	for _, args := range [][3]string{{"unknown", "x", "reason"}, {"rejected-call", "x", " "}} {
		p, r, err := ScrubGroupFields(args[0], args[1], args[2])
		if err == nil || p != "" || r != "" {
			t.Fatal("invalid input produced a summary")
		}
	}
}
