package mihomo

import (
	"errors"
	"reflect"
	"testing"
)

func TestSelectorGroupsAndDefaultGroup(t *testing.T) {
	t.Run("follows GLOBAL.all order and filters Selector only", func(t *testing.T) {
		resp := &ProxiesResponse{
			Proxies: map[string]ProxyInfo{
				"GLOBAL":   {Type: "Selector", All: []string{"DIRECT", "Auto", "Proxy", "Media", "Missing"}},
				"Auto":     {Type: "URLTest"},
				"Proxy":    {Type: "Selector"},
				"Media":    {Type: "Selector"},
				"Fallback": {Type: "Fallback"},
				"DIRECT":   {Type: "Direct"},
			},
		}
		got := SelectorGroups(resp)
		want := []string{"Proxy", "Media"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("SelectorGroups = %v, want %v", got, want)
		}
		if def := DefaultGroup(resp); def != "Proxy" {
			t.Fatalf("DefaultGroup = %q, want %q", def, "Proxy")
		}
	})

	t.Run("falls back to sorted Selector keys excluding GLOBAL when GLOBAL missing", func(t *testing.T) {
		resp := &ProxiesResponse{
			Proxies: map[string]ProxyInfo{
				"Zeta":  {Type: "Selector"},
				"Alpha": {Type: "Selector"},
				"Auto":  {Type: "URLTest"},
			},
		}
		got := SelectorGroups(resp)
		want := []string{"Alpha", "Zeta"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("SelectorGroups = %v, want %v", got, want)
		}
		if def := DefaultGroup(resp); def != "Alpha" {
			t.Fatalf("DefaultGroup = %q, want %q", def, "Alpha")
		}
	})

	t.Run("falls back when GLOBAL.all is empty", func(t *testing.T) {
		resp := &ProxiesResponse{
			Proxies: map[string]ProxyInfo{
				"GLOBAL": {Type: "Selector", All: nil},
				"B":      {Type: "Selector"},
				"A":      {Type: "Selector"},
			},
		}
		got := SelectorGroups(resp)
		want := []string{"A", "B"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("SelectorGroups = %v, want %v", got, want)
		}
	})

	t.Run("nil or empty returns empty", func(t *testing.T) {
		if got := SelectorGroups(nil); len(got) != 0 {
			t.Fatalf("expected empty slice, got %v", got)
		}
		if def := DefaultGroup(&ProxiesResponse{}); def != "" {
			t.Fatalf("expected empty DefaultGroup, got %q", def)
		}
	})
}

func TestMatchNode(t *testing.T) {
	all := []string{
		"HK",
		"HK 01",
		"HK 02",
		"JP Tokyo",
		"US Los Angeles",
		"us-west-01",
	}

	tests := []struct {
		name     string
		query    string
		want     string
		wantCand []string
		wantErr  error
	}{
		{name: "index 1", query: "1", want: "HK"},
		{name: "zero-padded index", query: "04", want: "JP Tokyo"},
		{name: "index zero invalid", query: "0", wantErr: ErrNotFound},
		{name: "index out of range", query: "99", wantErr: ErrNotFound},
		{name: "index overflow", query: "999999999999999999999999", wantErr: ErrNotFound},
		{name: "exact match beats substring ambiguity", query: "HK", want: "HK"},
		{name: "case-sensitive unique substring", query: "US", want: "US Los Angeles"},
		{name: "case-sensitive ambiguous", query: "HK 0", wantCand: []string{"HK 01", "HK 02"}, wantErr: ErrAmbiguous},
		{name: "case-insensitive unique fallback", query: "tokyo", want: "JP Tokyo"},
		{name: "case-insensitive ambiguous fallback", query: "Us", wantCand: []string{"US Los Angeles", "us-west-01"}, wantErr: ErrAmbiguous},
		{name: "not found", query: "Singapore", wantErr: ErrNotFound},
		{name: "empty query", query: "", wantErr: ErrNotFound},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, cand, err := MatchNode(all, tc.query)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("MatchNode(%q) error = %v, want %v", tc.query, err, tc.wantErr)
			}
			if got != tc.want {
				t.Fatalf("MatchNode(%q) = %q, want %q", tc.query, got, tc.want)
			}
			if !reflect.DeepEqual(cand, tc.wantCand) {
				t.Fatalf("MatchNode(%q) candidates = %v, want %v", tc.query, cand, tc.wantCand)
			}
		})
	}
}
