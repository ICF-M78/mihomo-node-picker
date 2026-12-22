package main

import (
	"reflect"
	"testing"
)

func TestMenuNameFilter(t *testing.T) {
	options, err := LoadConfig("config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if err := applyNameFilter(&options, `{"include":["新加坡","日本"],"exclude":["香港"]}`); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(options.Stability.IncludeNames, []string{"新加坡", "日本"}) || !reflect.DeepEqual(options.Stability.ExcludeNames, []string{"香港"}) {
		t.Fatal(options.Stability)
	}
	for _, raw := range []string{`{}`, `{"include":null,"exclude":[]}`, `{"include":[" "],"exclude":[]}`, `invalid`} {
		if err := applyNameFilter(&options, raw); err == nil {
			t.Fatalf("应拒绝无效筛选: %s", raw)
		}
	}
	if err := applyNameFilter(&options, `{"include":[],"exclude":[]}`); err != nil || len(options.Stability.IncludeNames) != 0 || len(options.Stability.ExcludeNames) != 0 {
		t.Fatal("空列表应清除筛选", err)
	}
}
