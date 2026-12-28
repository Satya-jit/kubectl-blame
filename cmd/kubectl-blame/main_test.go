package main

import (
	"reflect"
	"testing"
)

func TestResourceRef(t *testing.T) {
	tests := []struct {
		in      []string
		kind    string
		name    string
		wantErr bool
	}{
		{[]string{"deploy/checkout"}, "deploy", "checkout", false},
		{[]string{"deploy", "checkout"}, "deploy", "checkout", false},
		{[]string{"deployments.apps/checkout"}, "deployments.apps", "checkout", false},
		{[]string{"checkout"}, "", "", true},
		{[]string{"deploy/"}, "", "", true},
		{[]string{"/checkout"}, "", "", true},
		{nil, "", "", true},
		{[]string{"a", "b", "c"}, "", "", true},
	}
	for _, tt := range tests {
		kind, name, err := resourceRef(tt.in)
		if tt.wantErr && err == nil {
			t.Errorf("resourceRef(%v) should fail", tt.in)
		}
		if !tt.wantErr && (err != nil || kind != tt.kind || name != tt.name) {
			t.Errorf("resourceRef(%v) = %q, %q, %v", tt.in, kind, name, err)
		}
	}
}

func TestSplitArgs(t *testing.T) {
	tests := []struct {
		in          []string
		positionals []string
		flags       []string
	}{
		{
			[]string{"deploy/checkout", "-n", "prod"},
			[]string{"deploy/checkout"}, []string{"-n", "prod"},
		},
		{
			[]string{"-n", "prod", "deploy", "checkout"},
			[]string{"deploy", "checkout"}, []string{"-n", "prod"},
		},
		{
			[]string{"deploy/checkout", "-nprod", "-ojson"},
			[]string{"deploy/checkout"}, []string{"-n", "prod", "-o", "json"},
		},
		{
			[]string{"deploy/checkout", "--namespace=prod"},
			[]string{"deploy/checkout"}, []string{"--namespace=prod"},
		},
		{
			[]string{"--", "deploy/checkout"},
			[]string{"deploy/checkout"}, nil,
		},
	}
	for _, tt := range tests {
		pos, flags := splitArgs(tt.in)
		if !reflect.DeepEqual(pos, tt.positionals) || !reflect.DeepEqual(flags, tt.flags) {
			t.Errorf("splitArgs(%v) = %v, %v; want %v, %v",
				tt.in, pos, flags, tt.positionals, tt.flags)
		}
	}
}
