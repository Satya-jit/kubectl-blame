// Package blame answers "who changed this resource last, when, and
// was it GitOps or by hand?" from metadata.managedFields plus the
// usual tracking labels and annotations.
//
// It is pure logic over plain structs: no cluster access here, so
// every verdict is table-testable with fixture objects.
package blame

import (
	"fmt"
	"sort"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Via is how a manager most likely reached the API server.
type Via string

const (
	ViaGitOps     Via = "gitops"
	ViaHelm       Via = "helm"
	ViaKubectl    Via = "kubectl"
	ViaController Via = "controller"
	ViaUnknown    Via = "unknown"
)

// Verdict codes. These are stable: scripts may match on them, so
// rename the prose freely but not these strings.
const (
	CodeGitOpsManaged     = "gitops_managed"
	CodeMixedDriftRisk    = "mixed_drift_risk"
	CodeHandEdited        = "hand_edited"
	CodeHelmManaged       = "helm_managed"
	CodeControllerManaged = "controller_managed"
	CodeNoHistory         = "no_history"
	CodeUnknown           = "unknown"
)

// Resource is the slice of an object blame needs. The kube package
// fills it from an unstructured object, whatever the kind.
type Resource struct {
	Kind            string
	Name            string
	Namespace       string
	Generation      int64
	ResourceVersion string
	CreatedAt       time.Time
	Labels          map[string]string
	Annotations     map[string]string
	Finalizers      []string
	// DeletionTimestamp is set while the object is terminating.
	DeletionTimestamp *time.Time
	ManagedFields     []metav1.ManagedFieldsEntry
}

// Touch is one managedFields entry, digested.
type Touch struct {
	Manager     string    `json:"manager"`
	Via         Via       `json:"via"`
	Operation   string    `json:"operation"`
	Subresource string    `json:"subresource,omitempty"`
	Time        time.Time `json:"time,omitempty"`
	Fields      []string  `json:"fields,omitempty"`
}

// Report is the full answer.
type Report struct {
	Code        string   `json:"code"`
	Summary     string   `json:"summary"`
	Verdict     string   `json:"verdict"`
	LastTouched *Touch   `json:"lastTouched,omitempty"`
	Timeline    []Touch  `json:"timeline,omitempty"`
	Signals     []string `json:"signals,omitempty"`
}

// Analyze builds the report. now is injected so relative times are
// testable.
func Analyze(r Resource, now time.Time) Report {
	timeline := touches(r.ManagedFields)
	signals := signals(r)

	if len(timeline) == 0 {
		return Report{
			Code:    CodeNoHistory,
			Summary: "No managedFields history on this object, so there is nothing to blame.",
			Verdict: "managedFields is empty. That happens with very old objects, " +
				"objects created before server-side apply tracking, or fields stripped " +
				"by a tool in between. Labels and annotations below are the only clues left.",
			Signals: signals,
		}
	}

	last := lastMeaningful(timeline)
	code, verdict := verdict(r, timeline, signals)

	summary := fmt.Sprintf("Last touched %s by %s (%s)",
		relative(last.Time, now), displayManager(last.Manager), viaPhrase(last))
	if fields := headlineFields(last.Fields); fields != "" {
		summary += ", changed " + fields
	}
	summary += "."

	return Report{
		Code:        code,
		Summary:     summary,
		Verdict:     verdict,
		LastTouched: &last,
		Timeline:    timeline,
		Signals:     signals,
	}
}

// touches converts managedFields entries to Touches, newest first.
// Entries with no timestamp sort last: we know they happened, just
// not when.
func touches(entries []metav1.ManagedFieldsEntry) []Touch {
	out := make([]Touch, 0, len(entries))
	for _, e := range entries {
		t := Touch{
			Manager:     e.Manager,
			Via:         ClassifyManager(e.Manager),
			Operation:   string(e.Operation),
			Subresource: e.Subresource,
			Fields:      ParseFieldsV1(e.FieldsV1),
		}
		if e.Time != nil {
			t.Time = e.Time.Time
		}
		out = append(out, t)
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].Time.After(out[j].Time)
	})
	return out
}

// lastMeaningful picks the newest touch that is not a status
// write. Controllers update status constantly; "last touched by
// kubelet" would bury the change a human is asking about. Some
// controllers write status through the main resource, so fields
// count as well as the subresource name.
func lastMeaningful(timeline []Touch) Touch {
	for _, t := range timeline {
		if !isStatusTouch(t) {
			return t
		}
	}
	return timeline[0]
}

// isStatusTouch reports whether a touch only owns status fields,
// whether it came through the status subresource or not.
func isStatusTouch(t Touch) bool {
	if t.Subresource == "status" {
		return true
	}
	if len(t.Fields) == 0 {
		return false
	}
	for _, f := range t.Fields {
		if f != "status" && !strings.HasPrefix(f, "status.") {
			return false
		}
	}
	return true
}

// metadataOnly reports whether a touch owns nothing but metadata
// (labels/annotations). A kubectl rollout-restart annotation on a
// GitOps deployment is routine, not drift.
func metadataOnly(t Touch) bool {
	if len(t.Fields) == 0 {
		return false
	}
	for _, f := range t.Fields {
		if f != "metadata" && !strings.HasPrefix(f, "metadata.") {
			return false
		}
	}
	return true
}

func displayManager(manager string) string {
	if manager == "" {
		return "(unnamed manager)"
	}
	return manager
}

// ClassifyManager maps a managedFields manager name to how it most
// likely writes. Manager names are self-reported by clients, so this
// is a strong hint, never proof.
func ClassifyManager(manager string) Via {
	m := strings.ToLower(manager)
	switch {
	case strings.Contains(m, "argocd"), strings.Contains(m, "argo-cd"),
		m == "kustomize-controller", m == "helm-controller",
		m == "source-controller", strings.Contains(m, "flux"):
		return ViaGitOps
	case m == "helm", m == "helm.sh", strings.HasPrefix(m, "helm-"):
		return ViaHelm
	case strings.HasPrefix(m, "kubectl"):
		return ViaKubectl
	case strings.HasSuffix(m, "-controller"), strings.HasSuffix(m, "controller"),
		m == "kubelet", m == "kube-controller-manager", m == "kube-scheduler",
		knownOperators[m]:
		return ViaController
	default:
		return ViaUnknown
	}
}

// knownOperators are well-known in-cluster operators whose manager
// name carries no "-controller" suffix. They write spec/status as
// part of their job; calling them unknown would pollute verdicts on
// objects they legitimately own fields on.
var knownOperators = map[string]bool{
	"cert-manager": true, "external-secrets": true,
	"sealed-secrets": true, "kyverno": true, "gatekeeper": true,
	"velero": true, "prometheus-operator": true,
	"snapshot-controller": true, "csi-provisioner": true,
}

func viaPhrase(t Touch) string {
	switch t.Via {
	case ViaGitOps:
		return "GitOps sync"
	case ViaHelm:
		return "Helm"
	case ViaKubectl:
		return "by hand, via kubectl"
	case ViaController:
		return "controller"
	default:
		return "unknown client"
	}
}

// verdict decides the headline judgement. Only non-status touches
// count: a controller owning status fields is normal, not drift.
// Metadata-only kubectl touches (a rollout-restart annotation, say)
// do not make a GitOps object "mixed" either.
func verdict(r Resource, timeline []Touch, signals []string) (string, string) {
	var gitops, kubectl, kubectlMeta, helm, controller, unknown []Touch
	for _, t := range timeline {
		if isStatusTouch(t) {
			continue
		}
		switch t.Via {
		case ViaGitOps:
			gitops = append(gitops, t)
		case ViaKubectl:
			if metadataOnly(t) {
				kubectlMeta = append(kubectlMeta, t)
			} else {
				kubectl = append(kubectl, t)
			}
		case ViaHelm:
			helm = append(helm, t)
		case ViaController:
			controller = append(controller, t)
		default:
			unknown = append(unknown, t)
		}
	}

	// An unidentified writer owning real fields next to GitOps is
	// exactly the drift this tool exists to surface. Go-http-client
	// is client-go's default manager name when a program sets no
	// field manager, so name that possibility plainly.
	unknownNote := ""
	if len(unknown) > 0 {
		unknownNote = fmt.Sprintf(" Note: %s also owns fields here (%s) and "+
			"does not match a known GitOps, Helm, kubectl, or controller name.",
			displayManager(unknown[0].Manager), fieldsOr(unknown[0].Fields, "fields unknown"))
		if strings.EqualFold(unknown[0].Manager, "Go-http-client") {
			unknownNote += " Go-http-client is the default manager name for a" +
				" client-go program that set no field manager — some script or" +
				" operator wrote this without identifying itself."
		}
	}
	metaNote := ""
	if len(kubectlMeta) > 0 {
		metaNote = fmt.Sprintf(" %s touched metadata only (%s) — routine"+
			" (a rollout restart, say), not drift.",
			kubectlMeta[0].Manager, fieldsOr(kubectlMeta[0].Fields, "metadata"))
	}
	// A controller writing spec fields (HPA scaling spec.replicas
	// through the scale subresource is the classic) can fight GitOps
	// self-heal even with no human involved. Say so.
	controllerNote := ""
	for _, t := range controller {
		for _, f := range t.Fields {
			if strings.HasPrefix(f, "spec.") || t.Subresource == "scale" {
				controllerNote = fmt.Sprintf(" %s also writes %s — if that is"+
					" an autoscaler, make sure GitOps is told to ignore it or"+
					" the two will fight.", t.Manager, fieldsOr(t.Fields, "spec fields"))
				break
			}
		}
		if controllerNote != "" {
			break
		}
	}

	switch {
	case len(gitops) > 0 && len(kubectl) > 0:
		return CodeMixedDriftRisk, fmt.Sprintf(
			"Mixed ownership — drift risk. %s owns fields here, but %s also wrote "+
				"directly (%s). The next GitOps sync will likely overwrite the hand "+
				"edit, or fight it. If the change was intentional, put it in git; "+
				"if it was a hotfix, expect it to disappear.",
			gitops[0].Manager, kubectl[0].Manager, fieldsOr(kubectl[0].Fields, "fields unknown")) +
			unknownNote + controllerNote
	case len(gitops) > 0 && len(unknown) > 0:
		return CodeMixedDriftRisk, fmt.Sprintf(
			"Mixed ownership — drift risk. %s owns fields here, but an "+
				"unidentified writer does too.", gitops[0].Manager) +
			unknownNote + metaNote + controllerNote
	case len(gitops) > 0:
		return CodeGitOpsManaged, fmt.Sprintf(
			"GitOps-managed. %s is the only writer that matters here, and no "+
				"kubectl hand edits to spec fields show up in managedFields. To "+
				"change this resource, change it in git.", gitops[0].Manager) +
			metaNote + controllerNote
	case len(helm) > 0 && len(kubectl) > 0:
		return CodeMixedDriftRisk, "Helm-managed, but kubectl also wrote here " +
			"directly. The next helm upgrade will likely overwrite the hand edit." +
			unknownNote
	case len(helm) > 0:
		return CodeHelmManaged, "Helm-managed. Changes should go through the " +
			"chart values and a helm upgrade, not kubectl edits, or the next " +
			"upgrade will silently revert them." + metaNote + unknownNote
	case len(kubectl) > 0:
		return CodeHandEdited, "Hand-edited. kubectl is the writer in " +
			"managedFields and no GitOps or Helm manager shows up. Fine if " +
			"this cluster is run by hand; a surprise if you thought git owned it." +
			unknownNote
	case len(controller) > 0 && len(unknown) == 0:
		return CodeControllerManaged, "Controller-managed. Only controllers " +
			"write this object, which is normal for objects a controller creates " +
			"and owns (a ReplicaSet from a Deployment, for example). Blame the parent." +
			metaNote
	default:
		return CodeUnknown, "Unclear. The managers here do not match the usual " +
			"GitOps, Helm, or kubectl names, so this tool will not guess. " +
			"The timeline below is the evidence." + unknownNote
	}
}

// signals collects the label/annotation clues that corroborate (or
// contradict) the managedFields story.
func signals(r Resource) []string {
	var out []string
	if v, ok := r.Annotations["argocd.argoproj.io/tracking-id"]; ok {
		out = append(out, "Argo CD tracking-id annotation: "+v)
	}
	for _, k := range []string{
		"kustomize.toolkit.fluxcd.io/name",
		"helm.toolkit.fluxcd.io/name",
		"source.toolkit.fluxcd.io/name",
	} {
		if v, ok := r.Labels[k]; ok {
			ns := r.Labels[strings.Replace(k, "/name", "/namespace", 1)]
			out = append(out, fmt.Sprintf("Flux label %s=%s (namespace %s)", k, v, ns))
		}
	}
	if _, ok := r.Annotations["kubectl.kubernetes.io/last-applied-configuration"]; ok {
		out = append(out, "kubectl last-applied-configuration annotation present (client-side apply was used at some point)")
	}
	if v, ok := r.Annotations["meta.helm.sh/release-name"]; ok {
		out = append(out, "Helm release annotation: "+v+
			" in namespace "+r.Annotations["meta.helm.sh/release-namespace"])
	}
	if v, ok := r.Labels["app.kubernetes.io/managed-by"]; ok {
		out = append(out, "app.kubernetes.io/managed-by="+v)
	}
	if r.DeletionTimestamp != nil {
		s := "object is terminating (deletionTimestamp set)"
		if len(r.Finalizers) > 0 {
			s += "; finalizers still holding it: " + strings.Join(r.Finalizers, ", ")
		}
		out = append(out, s)
	}
	if r.Generation > 1 {
		out = append(out, fmt.Sprintf("generation %d — spec has changed %d times since creation",
			r.Generation, r.Generation-1))
	}
	return out
}

func fieldsOr(fields []string, fallback string) string {
	if len(fields) == 0 {
		return fallback
	}
	return strings.Join(limit(fields, 3), ", ")
}

func headlineFields(fields []string) string {
	// metadata noise (labels/annotations bookkeeping) makes a poor
	// headline; lead with spec-ish fields when there are any.
	var interesting []string
	for _, f := range fields {
		if !strings.HasPrefix(f, "metadata.") {
			interesting = append(interesting, f)
		}
	}
	if len(interesting) == 0 {
		interesting = fields
	}
	if len(interesting) == 0 {
		return ""
	}
	shown := limit(interesting, 3)
	s := strings.Join(shown, ", ")
	if len(interesting) > len(shown) {
		s += fmt.Sprintf(" (+%d more)", len(interesting)-len(shown))
	}
	return s
}

func limit(in []string, n int) []string {
	if len(in) <= n {
		return in
	}
	return in[:n]
}

// relative renders "2h ago" style times. Beyond a month the absolute
// date in the timeline table is more useful than "47d ago".
func relative(t, now time.Time) string {
	if t.IsZero() {
		return "at an unknown time"
	}
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	case d < 30*24*time.Hour:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	default:
		return "on " + t.Format("2006-01-02")
	}
}
