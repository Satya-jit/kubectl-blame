package blame_test

import (
	"fmt"
	"os"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/Satya-jit/kubectl-blame/internal/blame"
	"github.com/Satya-jit/kubectl-blame/internal/report"
)

// This example doubles as the demo output in the README. Run with:
//
//	go test ./internal/blame/ -run Example -v
func Example_drift() {
	now := time.Date(2026, 12, 28, 18, 0, 0, 0, time.UTC)
	at := func(ago time.Duration) *metav1.Time {
		t := metav1.NewTime(now.Add(-ago))
		return &t
	}
	res := blame.Resource{
		Kind: "Deployment", Name: "checkout", Namespace: "prod",
		Generation: 4,
		Annotations: map[string]string{
			"argocd.argoproj.io/tracking-id": "checkout:apps/Deployment:prod/checkout",
		},
		ManagedFields: []metav1.ManagedFieldsEntry{
			{
				Manager: "kubectl-edit", Operation: metav1.ManagedFieldsOperationUpdate,
				APIVersion: "apps/v1", Time: at(30 * time.Minute),
				FieldsV1: metav1.NewFieldsV1(`{"f:spec":{"f:replicas":{}}}`),
			},
			{
				Manager: "argocd-controller", Operation: metav1.ManagedFieldsOperationApply,
				APIVersion: "apps/v1", Time: at(2 * time.Hour),
				FieldsV1: metav1.NewFieldsV1(
					`{"f:spec":{"f:replicas":{},"f:template":{"f:spec":{"f:containers":{"k:{\"name\":\"app\"}":{"f:image":{}}}}}}}`),
			},
		},
	}
	_ = report.Text(os.Stdout, report.Result{
		Kind: res.Kind, Name: res.Name, Namespace: res.Namespace,
		Report: blame.Analyze(res, now),
	})
	fmt.Println()
	// Output:
	// prod/Deployment/checkout
	//
	// Last touched 30m ago by kubectl-edit (by hand, via kubectl), changed spec.replicas.
	//
	// Mixed ownership — drift risk. argocd-controller owns fields here, but kubectl-edit also wrote directly (spec.replicas). The next GitOps sync will likely overwrite the hand edit, or fight it. If the change was intentional, put it in git; if it was a hotfix, expect it to disappear.
	//
	// Timeline (newest first):
	//   WHEN              MANAGER            VIA      OP      FIELDS
	//   2026-12-28 17:30  kubectl-edit       kubectl  Update  spec.replicas
	//   2026-12-28 16:00  argocd-controller  gitops   Apply   spec.replicas, spec.template.spec.containers[name=app].image
	//
	// Signals:
	//   - Argo CD tracking-id annotation: checkout:apps/Deployment:prod/checkout
	//   - generation 4 — spec has changed 3 times since creation
}
