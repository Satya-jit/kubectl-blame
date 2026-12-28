package blame

import (
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

var now = time.Date(2026, 12, 28, 18, 0, 0, 0, time.UTC)

func entry(manager, op, sub string, ago time.Duration, fields string) metav1.ManagedFieldsEntry {
	t := metav1.NewTime(now.Add(-ago))
	e := metav1.ManagedFieldsEntry{
		Manager:     manager,
		Operation:   metav1.ManagedFieldsOperationType(op),
		Subresource: sub,
		APIVersion:  "apps/v1",
		Time:        &t,
	}
	if fields != "" {
		e.FieldsV1 = metav1.NewFieldsV1(fields)
	}
	return e
}

const specFields = `{"f:spec":{"f:replicas":{},"f:template":{"f:spec":{"f:containers":{"k:{\"name\":\"app\"}":{"f:image":{}}}}}}}`

func TestAnalyzeVerdicts(t *testing.T) {
	tests := []struct {
		name     string
		resource Resource
		wantCode string
		wantLast string // manager expected as last touched
	}{
		{
			name: "gitops only",
			resource: Resource{
				Kind: "Deployment", Name: "checkout", Namespace: "prod",
				Annotations: map[string]string{
					"argocd.argoproj.io/tracking-id": "checkout:apps/Deployment:prod/checkout",
				},
				ManagedFields: []metav1.ManagedFieldsEntry{
					entry("argocd-controller", "Apply", "", 2*time.Hour, specFields),
					entry("kube-controller-manager", "Update", "status", 5*time.Minute, `{"f:status":{}}`),
				},
			},
			wantCode: CodeGitOpsManaged,
			// Status write is newer but must not headline.
			wantLast: "argocd-controller",
		},
		{
			name: "flux gitops",
			resource: Resource{
				Kind: "Deployment", Name: "api", Namespace: "prod",
				Labels: map[string]string{
					"kustomize.toolkit.fluxcd.io/name":      "apps",
					"kustomize.toolkit.fluxcd.io/namespace": "flux-system",
				},
				ManagedFields: []metav1.ManagedFieldsEntry{
					entry("kustomize-controller", "Apply", "", time.Hour, specFields),
				},
			},
			wantCode: CodeGitOpsManaged,
			wantLast: "kustomize-controller",
		},
		{
			name: "hand edit only",
			resource: Resource{
				Kind: "ConfigMap", Name: "settings", Namespace: "prod",
				ManagedFields: []metav1.ManagedFieldsEntry{
					entry("kubectl-client-side-apply", "Update", "", 3*time.Hour, `{"f:data":{}}`),
				},
			},
			wantCode: CodeHandEdited,
			wantLast: "kubectl-client-side-apply",
		},
		{
			name: "mixed gitops and kubectl is drift risk",
			resource: Resource{
				Kind: "Deployment", Name: "checkout", Namespace: "prod",
				ManagedFields: []metav1.ManagedFieldsEntry{
					entry("kubectl-edit", "Update", "", 30*time.Minute, `{"f:spec":{"f:replicas":{}}}`),
					entry("argocd-controller", "Apply", "", 2*time.Hour, specFields),
				},
			},
			wantCode: CodeMixedDriftRisk,
			wantLast: "kubectl-edit",
		},
		{
			name: "helm only",
			resource: Resource{
				Kind: "Deployment", Name: "web", Namespace: "prod",
				Annotations: map[string]string{
					"meta.helm.sh/release-name":      "web",
					"meta.helm.sh/release-namespace": "prod",
				},
				Labels: map[string]string{"app.kubernetes.io/managed-by": "Helm"},
				ManagedFields: []metav1.ManagedFieldsEntry{
					entry("helm", "Apply", "", 24*time.Hour, specFields),
				},
			},
			wantCode: CodeHelmManaged,
			wantLast: "helm",
		},
		{
			name: "helm plus kubectl is drift risk",
			resource: Resource{
				Kind: "Deployment", Name: "web", Namespace: "prod",
				ManagedFields: []metav1.ManagedFieldsEntry{
					entry("kubectl-scale", "Update", "", time.Hour, `{"f:spec":{"f:replicas":{}}}`),
					entry("helm", "Apply", "", 24*time.Hour, specFields),
				},
			},
			wantCode: CodeMixedDriftRisk,
			wantLast: "kubectl-scale",
		},
		{
			name: "controller only",
			resource: Resource{
				Kind: "ReplicaSet", Name: "checkout-abc", Namespace: "prod",
				ManagedFields: []metav1.ManagedFieldsEntry{
					entry("kube-controller-manager", "Update", "", time.Hour, specFields),
				},
			},
			wantCode: CodeControllerManaged,
			wantLast: "kube-controller-manager",
		},
		{
			name: "unknown manager",
			resource: Resource{
				Kind: "Deployment", Name: "mystery", Namespace: "prod",
				ManagedFields: []metav1.ManagedFieldsEntry{
					entry("some-internal-tool", "Apply", "", time.Hour, specFields),
				},
			},
			wantCode: CodeUnknown,
			wantLast: "some-internal-tool",
		},
		{
			name: "no managedFields",
			resource: Resource{
				Kind: "Secret", Name: "old", Namespace: "prod",
			},
			wantCode: CodeNoHistory,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Analyze(tt.resource, now)
			if got.Code != tt.wantCode {
				t.Errorf("code = %q, want %q (summary: %s)", got.Code, tt.wantCode, got.Summary)
			}
			if tt.wantLast != "" {
				if got.LastTouched == nil || got.LastTouched.Manager != tt.wantLast {
					t.Errorf("lastTouched = %+v, want manager %q", got.LastTouched, tt.wantLast)
				}
			}
			if got.Summary == "" || got.Verdict == "" {
				t.Errorf("summary and verdict must both be set: %+v", got)
			}
		})
	}
}

func TestAnalyzeSummaryWording(t *testing.T) {
	r := Resource{
		Kind: "Deployment", Name: "checkout", Namespace: "prod",
		ManagedFields: []metav1.ManagedFieldsEntry{
			entry("argocd-controller", "Apply", "", 2*time.Hour, specFields),
		},
	}
	got := Analyze(r, now)
	want := "Last touched 2h ago by argocd-controller (GitOps sync)"
	if !strings.HasPrefix(got.Summary, want) {
		t.Errorf("summary = %q, want prefix %q", got.Summary, want)
	}
	if !strings.Contains(got.Summary, "spec.template.spec.containers[name=app].image") {
		t.Errorf("summary should name changed fields: %q", got.Summary)
	}
}

func TestTimelineNewestFirst(t *testing.T) {
	r := Resource{ManagedFields: []metav1.ManagedFieldsEntry{
		entry("kubectl-edit", "Update", "", 5*time.Hour, ""),
		entry("argocd-controller", "Apply", "", time.Hour, ""),
		entry("helm", "Apply", "", 3*time.Hour, ""),
	}}
	got := Analyze(r, now)
	want := []string{"argocd-controller", "helm", "kubectl-edit"}
	for i, w := range want {
		if got.Timeline[i].Manager != w {
			t.Errorf("timeline[%d] = %q, want %q", i, got.Timeline[i].Manager, w)
		}
	}
}

func TestParseFieldsV1(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want []string
	}{
		{
			name: "nested with associative key",
			raw:  specFields,
			want: []string{"spec.replicas", "spec.template.spec.containers[name=app].image"},
		},
		{
			name: "dot owns the field itself",
			raw:  `{"f:metadata":{"f:labels":{".":{},"f:app":{}}}}`,
			want: []string{"metadata.labels", "metadata.labels.app"},
		},
		{
			name: "set value and index",
			raw:  `{"f:spec":{"f:finalizers":{"v:\"protect\"":{}},"f:ports":{"i:0":{"f:port":{}}}}}`,
			want: []string{`spec.finalizers["protect"]`, "spec.ports[0].port"},
		},
		{
			name: "multi-key associative element",
			raw:  `{"f:spec":{"f:env":{"k:{\"name\":\"MODE\",\"value\":\"x\"}":{"f:value":{}}}}}`,
			want: []string{"spec.env[name=MODE,value=x].value"},
		},
		{name: "empty", raw: `{}`, want: nil},
		{name: "garbage", raw: `not json`, want: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ParseFieldsV1(metav1.NewFieldsV1(tt.raw))
			if strings.Join(got, "|") != strings.Join(tt.want, "|") {
				t.Errorf("ParseFieldsV1 = %v, want %v", got, tt.want)
			}
		})
	}
	if got := ParseFieldsV1(nil); got != nil {
		t.Errorf("ParseFieldsV1(nil) = %v, want nil", got)
	}
}

func TestClassifyManager(t *testing.T) {
	tests := map[string]Via{
		"argocd-controller":         ViaGitOps,
		"kustomize-controller":      ViaGitOps,
		"helm-controller":           ViaGitOps,
		"helm":                      ViaHelm,
		"kubectl-edit":              ViaKubectl,
		"kubectl-client-side-apply": ViaKubectl,
		"kube-controller-manager":   ViaController,
		"deployment-controller":     ViaController,
		"kubelet":                   ViaController,
		"cert-manager":              ViaController,
		"external-secrets":          ViaController,
		"Go-http-client":            ViaUnknown,
		"helm.sh":                   ViaHelm,
		"fluxcd":                    ViaGitOps,
	}
	for manager, want := range tests {
		if got := ClassifyManager(manager); got != want {
			t.Errorf("ClassifyManager(%q) = %q, want %q", manager, got, want)
		}
	}
}

// Regression tests from the self-audit: each case here was a false
// or misleading verdict before the fix.
func TestAnalyzeAuditRegressions(t *testing.T) {
	tests := []struct {
		name       string
		resource   Resource
		wantCode   string
		wantInText string // substring required in verdict or summary
	}{
		{
			name: "rollout restart annotation is not drift",
			resource: Resource{ManagedFields: []metav1.ManagedFieldsEntry{
				entry("kubectl-rollout", "Update", "", 10*time.Minute,
					`{"f:metadata":{"f:annotations":{"f:kubectl.kubernetes.io/restartedAt":{}}}}`),
				entry("argocd-controller", "Apply", "", 2*time.Hour, specFields),
			}},
			wantCode:   CodeGitOpsManaged,
			wantInText: "metadata only",
		},
		{
			name: "unknown writer next to gitops is drift risk",
			resource: Resource{ManagedFields: []metav1.ManagedFieldsEntry{
				entry("Go-http-client", "Update", "", time.Hour, `{"f:spec":{"f:replicas":{}}}`),
				entry("argocd-controller", "Apply", "", 2*time.Hour, specFields),
			}},
			wantCode:   CodeMixedDriftRisk,
			wantInText: "client-go program that set no field manager",
		},
		{
			name: "status fields without subresource do not pollute",
			resource: Resource{ManagedFields: []metav1.ManagedFieldsEntry{
				entry("some-operator", "Update", "", 5*time.Minute,
					`{"f:status":{"f:readyReplicas":{}}}`),
				entry("kustomize-controller", "Apply", "", 2*time.Hour, specFields),
			}},
			wantCode:   CodeGitOpsManaged,
			wantInText: "GitOps-managed",
		},
		{
			name: "hpa scale write next to gitops is called out",
			resource: Resource{ManagedFields: []metav1.ManagedFieldsEntry{
				entry("kube-controller-manager", "Update", "scale", 5*time.Minute,
					`{"f:spec":{"f:replicas":{}}}`),
				entry("argocd-controller", "Apply", "", 2*time.Hour, specFields),
			}},
			wantCode:   CodeGitOpsManaged,
			wantInText: "autoscaler",
		},
		{
			name: "known operator alone is controller-managed",
			resource: Resource{ManagedFields: []metav1.ManagedFieldsEntry{
				entry("external-secrets", "Apply", "", time.Hour, `{"f:data":{}}`),
			}},
			wantCode:   CodeControllerManaged,
			wantInText: "Controller-managed",
		},
		{
			name: "helm.sh manager is helm",
			resource: Resource{ManagedFields: []metav1.ManagedFieldsEntry{
				entry("helm.sh", "Apply", "", time.Hour, specFields),
			}},
			wantCode:   CodeHelmManaged,
			wantInText: "Helm-managed",
		},
		{
			name: "unnamed manager does not render blank",
			resource: Resource{ManagedFields: []metav1.ManagedFieldsEntry{
				entry("", "Update", "", time.Hour, specFields),
			}},
			wantCode:   CodeUnknown,
			wantInText: "(unnamed manager)",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Analyze(tt.resource, now)
			if got.Code != tt.wantCode {
				t.Errorf("code = %q, want %q (verdict: %s)", got.Code, tt.wantCode, got.Verdict)
			}
			if !strings.Contains(got.Verdict+got.Summary, tt.wantInText) {
				t.Errorf("want %q in verdict/summary, got summary=%q verdict=%q",
					tt.wantInText, got.Summary, got.Verdict)
			}
		})
	}
}

func TestTerminatingSignal(t *testing.T) {
	ts := now.Add(-time.Hour)
	r := Resource{
		DeletionTimestamp: &ts,
		Finalizers:        []string{"protect.example.com/finalizer"},
		ManagedFields: []metav1.ManagedFieldsEntry{
			entry("argocd-controller", "Apply", "", 2*time.Hour, specFields),
		},
	}
	got := Analyze(r, now)
	joined := strings.Join(got.Signals, "\n")
	if !strings.Contains(joined, "terminating") ||
		!strings.Contains(joined, "protect.example.com/finalizer") {
		t.Errorf("terminating signal missing: %v", got.Signals)
	}
}
