package main

import (
	"strings"
	"testing"
)

func TestWaitCatalogKeys(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want catalogKey
	}{
		{"KEY: 7:72057596000000000 (a123b456c789)", catalogKey{7, "hobt", "72057596000000000"}},
		{"key: 07:72057596000000001 (A123B456C789)", catalogKey{7, "hobt", "72057596000000001"}},
		{"OBJECT: 7:123456:0", catalogKey{7, "object", "123456"}},
		{"PAGE: 7:1:431", catalogKey{7, "database", ""}},
		{"RID: 7:1:431:6", catalogKey{7, "database", ""}},
	} {
		if got, ok := waitKey(tc.raw); !ok || got != tc.want {
			t.Errorf("%s: got %+v, ok=%v", tc.raw, got, ok)
		}
	}
	for _, raw := range []string{"KEY: 0:42", "KEY: 7:-1", "KEY: 2147483648:123456", "KEY: 7:9223372036854775808", "KEY: 7:123456; SELECT 1", "EXCHANGE: 7:42"} {
		if _, ok := waitKey(raw); ok {
			t.Errorf("must not use %q as a catalog key", raw)
		}
	}
}

func TestResourceCatalogKey(t *testing.T) {
	a := catalogKey{7, "hobt", "72057596000000001"}
	b := catalogKey{7, "hobt", "72057596000000002"}
	waiters := map[string][]catalogKey{"r": {a, a}}
	r := Resource{ID: "r", Kind: "keylock", Attrs: map[string]string{"currentdb": "4", "associatedObjectId": "42"}}
	if got, note := resourceKey(r, waiters); got != a || note != "" {
		t.Fatalf("unique waiter: %+v %q", got, note)
	}
	waiters["r"] = append(waiters["r"], b)
	if got, note := resourceKey(r, waiters); got.db != 0 || !strings.Contains(note, "多个") {
		t.Fatalf("multiple waiter keys must be considered ambiguous: %+v %q", got, note)
	}
	r.Attrs["dbid"] = "9"
	if got, _ := resourceKey(r, waiters); got != (catalogKey{9, "database", ""}) {
		t.Fatalf("conflict with resource dbid: %+v", got)
	}
	r.Kind = "pagelock"
	if got, _ := resourceKey(r, waiters); got.kind != "database" {
		t.Fatalf("no page heuristic: %+v", got)
	}
	r.Kind, r.Attrs["objid"] = "objectlock", "123"
	if got, _ := resourceKey(r, waiters); got != (catalogKey{9, "object", "123"}) {
		t.Fatalf("explicit object: %+v", got)
	}
	r.Kind, r.Attrs["hobtid"] = "keylock", "42; SELECT 1"
	if got, note := resourceKey(r, waiters); got.db != 0 || !strings.Contains(note, "HoBT ID 无效") {
		t.Fatalf("invalid HoBT: %+v %q", got, note)
	}
}
