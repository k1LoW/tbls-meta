package bq

import (
	"reflect"
	"testing"
)

func TestKeyValueLabels(t *testing.T) {
	tests := []struct {
		name      string
		labels    []string
		wantKV    []string
		wantOther []string
	}{
		{
			name:   "empty",
			labels: []string{},
		},
		{
			name:   "key:value labels",
			labels: []string{"env:prod", "team:data"},
			wantKV: []string{"env:prod", "team:data"},
		},
		{
			name:      "labels without colon",
			labels:    []string{"pii", "deprecated"},
			wantOther: []string{"pii", "deprecated"},
		},
		{
			name:      "mixed, order preserved",
			labels:    []string{"pii", "env:prod", "deprecated", "team:data"},
			wantKV:    []string{"env:prod", "team:data"},
			wantOther: []string{"pii", "deprecated"},
		},
		{
			name:   "empty value",
			labels: []string{"key:"},
			wantKV: []string{"key:"},
		},
		{
			name:   "more than one colon",
			labels: []string{"key:a:b"},
			wantKV: []string{"key:a:b"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			kv, other := keyValueLabels(tt.labels)
			if !reflect.DeepEqual(kv, tt.wantKV) {
				t.Errorf("kv: got %v, want %v", kv, tt.wantKV)
			}
			if !reflect.DeepEqual(other, tt.wantOther) {
				t.Errorf("other: got %v, want %v", other, tt.wantOther)
			}
		})
	}
}
