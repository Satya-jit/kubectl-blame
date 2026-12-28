// Package kube is the thin cluster-access layer: build clients from
// kubeconfig flags, resolve whatever kind the user typed, fetch the
// object. Everything testable lives in blame; this package only
// talks to the API server.
package kube

import (
	"context"
	"fmt"
	"strings"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/discovery/cached/memory"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/restmapper"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/Satya-jit/kubectl-blame/internal/blame"
)

// Options mirror the CLI flags that affect cluster access.
type Options struct {
	Kubeconfig string
	Context    string
	Namespace  string // empty means: namespace from kubeconfig context, else "default"
}

// Client wraps the pieces of client-go we use, so tests can pass fakes.
type Client struct {
	Dynamic   dynamic.Interface
	Mapper    meta.RESTMapper
	Namespace string
}

// New builds real clients from kubeconfig (standard loading rules:
// --kubeconfig, else $KUBECONFIG, else ~/.kube/config).
func New(opts Options) (*Client, error) {
	loading := clientcmd.NewDefaultClientConfigLoadingRules()
	if opts.Kubeconfig != "" {
		loading.ExplicitPath = opts.Kubeconfig
	}
	overrides := &clientcmd.ConfigOverrides{}
	if opts.Context != "" {
		overrides.CurrentContext = opts.Context
	}
	cc := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(loading, overrides)

	cfg, err := cc.ClientConfig()
	if err != nil {
		return nil, fmt.Errorf("load kubeconfig: %w", err)
	}
	dyn, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("build client: %w", err)
	}
	disc, err := discovery.NewDiscoveryClientForConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("build discovery client: %w", err)
	}

	ns := opts.Namespace
	if ns == "" {
		if ctxNS, _, err := cc.Namespace(); err == nil && ctxNS != "" {
			ns = ctxNS
		} else {
			ns = "default"
		}
	}
	return &Client{
		Dynamic:   dyn,
		Mapper:    restmapper.NewDeferredDiscoveryRESTMapper(memory.NewMemCacheClient(disc)),
		Namespace: ns,
	}, nil
}

// aliases are the short names kubectl users actually type. The REST
// mapper handles plurals and Kinds; it does not know "deploy".
var aliases = map[string]string{
	"deploy": "deployments", "po": "pods", "svc": "services",
	"cm": "configmaps", "ing": "ingresses", "sts": "statefulsets",
	"ds": "daemonsets", "rs": "replicasets", "ns": "namespaces",
	"sa": "serviceaccounts", "pvc": "persistentvolumeclaims",
	"pv": "persistentvolumes", "hpa": "horizontalpodautoscalers",
	"cj": "cronjobs", "netpol": "networkpolicies",
}

// Get resolves kind (deploy, deployments, Deployment,
// deployments.apps all work) and fetches name. Cluster-scoped kinds
// ignore the namespace.
func (c *Client) Get(ctx context.Context, kind, name string) (blame.Resource, error) {
	mapping, err := c.resolve(kind)
	if err != nil {
		return blame.Resource{}, err
	}

	var obj *unstructured.Unstructured
	if mapping.Scope.Name() == meta.RESTScopeNameNamespace {
		obj, err = c.Dynamic.Resource(mapping.Resource).Namespace(c.Namespace).
			Get(ctx, name, metav1.GetOptions{})
	} else {
		obj, err = c.Dynamic.Resource(mapping.Resource).
			Get(ctx, name, metav1.GetOptions{})
	}
	if err != nil {
		return blame.Resource{}, err
	}
	return toResource(obj), nil
}

func (c *Client) resolve(kind string) (*meta.RESTMapping, error) {
	input := strings.ToLower(kind)
	group := ""
	// "deployments.apps" form: resource.group
	if i := strings.Index(input, "."); i > 0 {
		group = input[i+1:]
		input = input[:i]
	}
	if alias, ok := aliases[input]; ok {
		input = alias
	}

	// Try as a resource name first (deployments), then as a Kind
	// (Deployment, typed in any case).
	if gvr, err := c.Mapper.ResourceFor(schema.GroupVersionResource{
		Group: group, Resource: input,
	}); err == nil {
		if gvk, err := c.Mapper.KindFor(gvr); err == nil {
			if mapping, err := c.Mapper.RESTMapping(gvk.GroupKind(), gvk.Version); err == nil {
				return mapping, nil
			}
		}
	}
	kindName := strings.ToUpper(input[:1]) + input[1:]
	// Singularise the naive way for Kind lookup: deployments -> Deployment.
	kindName = strings.TrimSuffix(kindName, "s")
	if mapping, err := c.Mapper.RESTMapping(
		schema.GroupKind{Group: group, Kind: kindName}); err == nil {
		return mapping, nil
	}
	return nil, fmt.Errorf("unknown resource type %q — try the plural (deployments), "+
		"the Kind (Deployment), or resource.group (deployments.apps)", kind)
}

func toResource(obj *unstructured.Unstructured) blame.Resource {
	r := blame.Resource{
		Kind:            obj.GetKind(),
		Name:            obj.GetName(),
		Namespace:       obj.GetNamespace(),
		Generation:      obj.GetGeneration(),
		ResourceVersion: obj.GetResourceVersion(),
		CreatedAt:       obj.GetCreationTimestamp().Time,
		Labels:          obj.GetLabels(),
		Annotations:     obj.GetAnnotations(),
		Finalizers:      obj.GetFinalizers(),
		ManagedFields:   obj.GetManagedFields(),
	}
	if ts := obj.GetDeletionTimestamp(); ts != nil {
		t := ts.Time
		r.DeletionTimestamp = &t
	}
	return r
}
