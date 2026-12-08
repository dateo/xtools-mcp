package main

import (
	"slices"
	"testing"
)

func TestSplit(t *testing.T) {
	for _, c := range []struct {
		name          string
		args          []string
		first, second []string
	}{
		{"strip", []string{"-D", "-x", "-T", "a"}, []string{"-D", "-x", "a"}, []string{"-T", "a"}},
		{"strip", []string{"-D", "-x", "-T", "a", "-o", "b"}, []string{"-D", "-x", "a", "-o", "b"}, []string{"-T", "b"}},
		{"strip", []string{"-D", "-x", "-T", "a", "b"}, []string{"-D", "-x", "a", "b"}, []string{"-T", "a", "b"}},
		{"strip", []string{"-D", "-S", "a", "-o", "b"}, nil, nil},
		{"strip", []string{"-D", "a"}, nil, nil},
		{"strip", []string{"-x", "-T", "-R", "sect", "a"}, nil, nil},
		{"strip", []string{"-x", "-T", "a", "b", "-o", "c"}, nil, nil},
		{"llvm-objcopy", []string{"-x", "-T", "a"}, nil, nil},
		{"bitcode_strip", []string{"-x", "-T", "a"}, nil, nil},
	} {
		first, second, ok := split(c.name, c.args)
		if ok != (c.first != nil) || !slices.Equal(first, c.first) || !slices.Equal(second, c.second) {
			t.Errorf("split(%s %q) = %q, %q, %v; want %q, %q", c.name, c.args, first, second, ok, c.first, c.second)
		}
	}
}
