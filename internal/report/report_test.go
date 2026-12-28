package report

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Satya-jit/kubectl-blame/internal/blame"
)

func sample() Result {
	return Result{
		Kind: "Deployment", Name: "checkout", Namespace: "prod",
		Generation: 4, ResourceVersion: "12345",
		CreatedAt: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
		Report: blame.Report{
			Code:    blame.CodeMixedDriftRisk,
			Summary: "Last touched 30m ago by kubectl-edit (by hand, via kubectl), changed spec.replicas.",
			Verdict: "Mixed ownership — drift risk.",
			Timeline: []blame.Touch{
				{Manager: "kubectl-edit", Via: blame.ViaKubectl, Operation: "Update",
					Time:   time.Date(2026, 12, 28, 17, 30, 0, 0, time.UTC),
					Fields: []string{"spec.replicas"}},
			},
			Signals: []string{"generation 4 — spec has changed 3 times since creation"},
		},
	}
}

func TestText(t *testing.T) {
	var buf bytes.Buffer
	if err := Text(&buf, sample()); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{
		"prod/Deployment/checkout", "Last touched 30m ago",
		"Mixed ownership", "kubectl-edit", "spec.replicas", "Signals:",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("text output missing %q:\n%s", want, out)
		}
	}
}

func TestJSONHasStableCode(t *testing.T) {
	var buf bytes.Buffer
	if err := JSON(&buf, sample()); err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(buf.Bytes(), &decoded); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	rep, ok := decoded["report"].(map[string]any)
	if !ok || rep["code"] != "mixed_drift_risk" {
		t.Errorf("report.code missing or wrong: %v", decoded["report"])
	}
}
