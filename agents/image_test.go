package agents

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"regexp"
	"testing"
)

var goSumPinRe = regexp.MustCompile(`(?m)^\s*# go\.sum sha256: ([0-9a-f]{64})$`)

// Not trust the pin alone: the image froze go.sum's modules at build time, and agents have no network,
// so claude's sandbox checks fail on any module added since (first build run, 2026-12-12).
func TestRuntimeImageMatchesGoSum(t *testing.T) {
	h, err := os.ReadFile("harness.yaml")
	if err != nil {
		t.Fatal(err)
	}
	// Not one pin: kagent-go and claude-code each bake in go.sum's modules.
	pins := goSumPinRe.FindAllSubmatch(h, -1)
	if len(pins) != 2 {
		t.Fatalf("agents/harness.yaml: want a `# go.sum sha256:` line above each of the 2 Go images, found %d", len(pins))
	}
	sum, err := os.ReadFile("../go.sum")
	if err != nil {
		t.Fatal(err)
	}
	got := sha256.Sum256(sum)
	for _, m := range pins {
		if want := string(m[1]); hex.EncodeToString(got[:]) != want {
			t.Errorf("go.sum changed since a Go runtime image was built (pin says %s, go.sum is %x): "+
				"rebuild via workflow runtime-images, pin the new digests and hash in agents/harness.yaml", want, got)
		}
	}
}
