package bq

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"cloud.google.com/go/bigquery"
	"github.com/k1LoW/tbls/schema"
	"google.golang.org/api/option"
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

func testSchema(labels ...string) *schema.Schema {
	ls := schema.Labels{}
	for _, l := range labels {
		ls = append(ls, &schema.Label{Name: l})
	}
	return &schema.Schema{Name: "ds", Labels: ls, Tables: []*schema.Table{{Name: "users", Labels: ls}}}
}

func TestApplyLabels(t *testing.T) {
	tests := []struct {
		name     string
		from, to []string
		want     map[string]any // nil means the labels field is not sent
	}{
		{"create", nil, []string{"k:a"}, map[string]any{"k": "a"}},
		{"remove", []string{"k:a"}, nil, map[string]any{"k": nil}},
		{"change value", []string{"k:a"}, []string{"k:b"}, map[string]any{"k": "b"}},
		{"change one, remove another", []string{"k:a", "x:y"}, []string{"k:b"}, map[string]any{"k": "b", "x": nil}},
		{"both old and new value in to", []string{"k:a"}, []string{"k:a", "k:b"}, map[string]any{"k": "b"}},
		{"new value sorts before the old one", []string{"k:b"}, []string{"k:a", "k:b"}, map[string]any{"k": "a"}},
		{"more than one colon", nil, []string{"key:a:b"}, map[string]any{"key": "a:b"}},
		{"change only after the second colon", []string{"k:a:b"}, []string{"k:a:c"}, map[string]any{"k": "a:c"}},
		{"empty value", nil, []string{"k:"}, map[string]any{"k": ""}},
		{"skip label without colon", nil, []string{"pii", "k:a"}, map[string]any{"k": "a"}},
		{"only label without colon", nil, []string{"pii"}, nil},
		{"replaced by label without colon", []string{"k:a"}, []string{"k"}, map[string]any{"k": nil}},
		{"no change", []string{"k:a"}, []string{"k:a"}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := map[string]map[string]any{}
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPatch {
					var body struct {
						Labels map[string]any `json:"labels"`
					}
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Error(err)
					}
					got[r.URL.Path] = body.Labels
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte("{}"))
			}))
			defer ts.Close()

			ctx := context.Background()
			client, err := bigquery.NewClient(ctx, "p", option.WithEndpoint(ts.URL), option.WithoutAuthentication())
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := client.Close(); err != nil {
					t.Error(err)
				}
			}()

			if err := New(client, "ds").Apply(ctx, testSchema(tt.from...), testSchema(tt.to...)); err != nil {
				t.Fatal(err)
			}
			want := map[string]map[string]any{
				"/projects/p/datasets/ds":              tt.want,
				"/projects/p/datasets/ds/tables/users": tt.want,
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("got %v, want %v", got, want)
			}
		})
	}
}

func TestPlanLabels(t *testing.T) {
	tests := []struct {
		name     string
		from, to []string
		wantDiff bool
	}{
		{"only label without colon", nil, []string{"pii"}, false},
		{"label without colon next to an unchanged label", []string{"k:a"}, []string{"k:a", "pii"}, false},
		{"change value", []string{"k:a"}, []string{"k:b"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			diffs, err := New(nil, "ds").Plan(context.Background(), testSchema(tt.from...), testSchema(tt.to...))
			if err != nil {
				t.Fatal(err)
			}
			if len(diffs) != 1 {
				t.Fatalf("got %d diffs, want 1", len(diffs))
			}
			if got := diffs[0].FromContent != diffs[0].ToContent; got != tt.wantDiff {
				t.Errorf("got diff %v, want %v\nfrom:\n%s\nto:\n%s", got, tt.wantDiff, diffs[0].FromContent, diffs[0].ToContent)
			}
		})
	}
}
