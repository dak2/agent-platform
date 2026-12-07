package factory

import "testing"

func TestCIVerdict(t *testing.T) {
	ok := Check{ID: 1, Name: "test", Status: "completed", Conclusion: "success"}
	bad := Check{ID: 2, Name: "test", Status: "completed", Conclusion: "failure"}
	tests := []struct {
		name    string
		checks  []Check
		changed []string
		want    CIState
		failed  int
	}{
		{"no run yet", nil, []string{"a.go"}, CIPending, 0},
		{"other check only", []Check{{Name: "lint", Status: "completed", Conclusion: "success"}}, nil, CIPending, 0},
		{"in progress", []Check{{Name: "test", Status: "in_progress"}}, nil, CIPending, 0},
		{"pass", []Check{ok}, []string{"a.go"}, CIPassed, 0},
		{"fail", []Check{bad}, nil, CIFailed, 1},
		{"timed out is a failure", []Check{{ID: 3, Name: "test", Status: "completed", Conclusion: "timed_out"}}, nil, CIFailed, 1},
		{"push and pull_request runs, one fails", []Check{ok, bad}, nil, CIFailed, 1},
		{"one still running", []Check{bad, {Name: "test", Status: "queued"}}, nil, CIPending, 0},
		{"cancelled", []Check{{Name: "test", Status: "completed", Conclusion: "cancelled"}}, nil, CIUntrusted, 0},
		{"skipped", []Check{{Name: "test", Status: "completed", Conclusion: "skipped"}}, nil, CIUntrusted, 0},
		{"workflow changed", []Check{ok}, []string{"a.go", ".github/workflows/ci.yml"}, CIUntrusted, 0},
		{"workflow changed, no run yet", nil, []string{".github/x"}, CIUntrusted, 0},
	}
	for _, tt := range tests {
		got := CIVerdict(tt.checks, tt.changed)
		if got.State != tt.want || len(got.Failed) != tt.failed {
			t.Errorf("%s: got %+v, want state %d failed %d", tt.name, got, tt.want, tt.failed)
		}
		if got.State == CIUntrusted && got.Reason == "" {
			t.Errorf("%s: untrusted without reason", tt.name)
		}
	}
}
