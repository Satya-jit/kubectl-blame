package kube

import (
	"context"
	"testing"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic/fake"
)

func testClient() *Client {
	deploy := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "apps/v1",
		"kind":       "Deployment",
		"metadata": map[string]any{
			"name":      "checkout",
			"namespace": "prod",
		},
	}}
	node := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1",
		"kind":       "Node",
		"metadata":   map[string]any{"name": "node-1"},
	}}
	scheme := runtime.NewScheme()
	dyn := fake.NewSimpleDynamicClient(scheme, deploy, node)

	mapper := meta.NewDefaultRESTMapper([]schema.GroupVersion{
		{Group: "apps", Version: "v1"},
		{Group: "", Version: "v1"},
	})
	mapper.Add(schema.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"},
		meta.RESTScopeNamespace)
	mapper.Add(schema.GroupVersionKind{Group: "", Version: "v1", Kind: "Node"},
		meta.RESTScopeRoot)

	return &Client{Dynamic: dyn, Mapper: mapper, Namespace: "prod"}
}

func TestGetResolvesKindSpellings(t *testing.T) {
	c := testClient()
	for _, kind := range []string{"deploy", "deployments", "Deployment", "deployments.apps"} {
		res, err := c.Get(context.Background(), kind, "checkout")
		if err != nil {
			t.Errorf("Get(%q): %v", kind, err)
			continue
		}
		if res.Kind != "Deployment" || res.Name != "checkout" || res.Namespace != "prod" {
			t.Errorf("Get(%q) = %+v", kind, res)
		}
	}
}

func TestGetClusterScoped(t *testing.T) {
	c := testClient()
	res, err := c.Get(context.Background(), "nodes", "node-1")
	if err != nil {
		t.Fatalf("Get(nodes): %v", err)
	}
	if res.Kind != "Node" || res.Namespace != "" {
		t.Errorf("Get(nodes) = %+v", res)
	}
}

func TestGetUnknownKind(t *testing.T) {
	c := testClient()
	if _, err := c.Get(context.Background(), "widgets", "x"); err == nil {
		t.Error("Get(widgets) should fail")
	}
}

func TestGetNotFound(t *testing.T) {
	c := testClient()
	if _, err := c.Get(context.Background(), "deploy", "nope"); err == nil {
		t.Error("Get of missing deployment should fail")
	}
}

// ManagedFields must survive the unstructured round-trip; blame is
// useless without them.
func TestGetCarriesManagedFields(t *testing.T) {
	c := testClient()
	now := metav1.Now()
	obj, err := c.Dynamic.Resource(schema.GroupVersionResource{
		Group: "apps", Version: "v1", Resource: "deployments",
	}).Namespace("prod").Get(context.Background(), "checkout", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	obj.SetManagedFields([]metav1.ManagedFieldsEntry{
		{Manager: "argocd-controller", Operation: metav1.ManagedFieldsOperationApply, Time: &now},
	})
	if _, err := c.Dynamic.Resource(schema.GroupVersionResource{
		Group: "apps", Version: "v1", Resource: "deployments",
	}).Namespace("prod").Update(context.Background(), obj, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}

	res, err := c.Get(context.Background(), "deploy", "checkout")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.ManagedFields) != 1 || res.ManagedFields[0].Manager != "argocd-controller" {
		t.Errorf("managedFields lost: %+v", res.ManagedFields)
	}
}
