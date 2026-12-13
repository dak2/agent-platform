package harness

import (
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/dak2/agent-platform/internal/factory"
	"github.com/dak2/agent-platform/internal/ledger"
)

// Not one window for both: the merge budget is weekly, but a pause must outlast a few quiet weeks.
func History(sigs []ledger.Signal, mergesSince, revertsSince time.Time) map[string]factory.AreaHistory {
	h := map[string]factory.AreaHistory{}
	for _, s := range sigs {
		areas := map[string]bool{}
		for _, p := range s.Paths {
			areas[factory.Area(p)] = true
		}
		for a := range areas {
			x := h[a]
			switch s.Kind {
			case factory.SigAutoMerge:
				if !s.Time.Before(mergesSince) {
					x.AutoMerges++
				}
			case factory.SigRevert, factory.SigWatchRevert:
				if !s.Time.Before(revertsSince) {
					x.Reverts++
				}
			}
			h[a] = x
		}
	}
	return h
}

type evalFile struct {
	Tasks map[string]bool `json:"tasks"`
	factory.Cost
}

// Not fail on missing cost fields: Gate treats unknown cost as human merge.
func ReadEval(path string) (factory.EvalRun, factory.Cost, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, factory.Cost{}, err
	}
	var f evalFile
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, factory.Cost{}, fmt.Errorf("%s: %w", path, err)
	}
	if f.Tasks == nil {
		return nil, factory.Cost{}, fmt.Errorf("%s: no tasks", path)
	}
	return factory.EvalRun(f.Tasks), f.Cost, nil
}
