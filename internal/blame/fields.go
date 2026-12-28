package blame

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// ParseFieldsV1 flattens a managedFields fieldsV1 blob into dotted
// field paths, e.g.
//
//	{"f:spec":{"f:template":{"f:spec":{"f:containers":
//	  {"k:{\"name\":\"app\"}":{"f:image":{}}}}}}}
//
// becomes ["spec.template.spec.containers[name=app].image"].
//
// Key prefixes in fieldsV1: "f:" a struct field, "k:" an associative
// list element keyed by the JSON after it, "v:" a set element value,
// "i:" a list index, and "." meaning "this field itself is owned".
func ParseFieldsV1(f *metav1.FieldsV1) []string {
	if f == nil || len(f.GetRawBytes()) == 0 {
		return nil
	}
	var root map[string]any
	if err := json.Unmarshal(f.GetRawBytes(), &root); err != nil {
		return nil
	}
	var out []string
	walkFields(root, "", &out)
	sort.Strings(out)
	return out
}

func walkFields(node map[string]any, prefix string, out *[]string) {
	if len(node) == 0 {
		if prefix != "" {
			*out = append(*out, prefix)
		}
		return
	}
	keys := make([]string, 0, len(node))
	for k := range node {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, k := range keys {
		child, _ := node[k].(map[string]any)
		switch {
		case k == ".":
			// The field at prefix is itself owned, on top of any
			// children listed beside the dot.
			if prefix != "" {
				*out = append(*out, prefix)
			}
		case strings.HasPrefix(k, "f:"):
			walkFields(child, join(prefix, strings.TrimPrefix(k, "f:")), out)
		case strings.HasPrefix(k, "k:"):
			walkFields(child, prefix+assocKey(strings.TrimPrefix(k, "k:")), out)
		case strings.HasPrefix(k, "v:"):
			walkFields(child, prefix+"["+strings.TrimPrefix(k, "v:")+"]", out)
		case strings.HasPrefix(k, "i:"):
			walkFields(child, prefix+"["+strings.TrimPrefix(k, "i:")+"]", out)
		default:
			// Unknown prefix: keep the raw key rather than dropping
			// evidence on the floor.
			walkFields(child, join(prefix, k), out)
		}
	}
}

func join(prefix, field string) string {
	if prefix == "" {
		return field
	}
	return prefix + "." + field
}

// assocKey renders `{"name":"app"}` as `[name=app]`. Multi-key
// elements (rare) render as [k1=v1,k2=v2] in sorted key order.
func assocKey(raw string) string {
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil || len(m) == 0 {
		return "[" + raw + "]"
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%v", k, m[k]))
	}
	return "[" + strings.Join(parts, ",") + "]"
}
