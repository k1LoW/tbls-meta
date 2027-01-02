package bq

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"cloud.google.com/go/bigquery"
	"github.com/k1LoW/tbls-meta/drivers"
	"github.com/k1LoW/tbls/schema"
	"gopkg.in/yaml.v2"
)

type Table struct {
	Name    string        `yaml:"name"`
	Desc    string        `yaml:"description,omitempty"`
	Labels  []string      `yaml:"labels,omitempty"`
	Columns yaml.MapSlice `yaml:"columns,omitempty"`
}

func (t *Table) FindColumnDescByName(name string) (string, error) {
	for _, i := range t.Columns {
		if i.Key.(string) == name {
			return i.Value.(string), nil
		}
	}
	return "", fmt.Errorf("not found column '%s'", name)
}

type Schema struct {
	Name   string   `yaml:"name"`
	Desc   string   `yaml:"description,omitempty"`
	Labels []string `yaml:"labels,omitempty"`
	Tables []*Table `yaml:"tables,omitempty"`
}

func (s Schema) FindTableByName(name string) (*Table, error) {
	for _, t := range s.Tables {
		if t.Name == name {
			return t, nil
		}
	}
	return nil, fmt.Errorf("not found table '%s'", name)
}

type Bigquery struct {
	client    *bigquery.Client
	datasetID string
}

// New returns new Bigquery
func New(client *bigquery.Client, datasetID string) *Bigquery {
	return &Bigquery{
		client:    client,
		datasetID: datasetID,
	}
}

func (b *Bigquery) Plan(ctx context.Context, from, to *schema.Schema) (drivers.Diffs, error) {
	diffs := drivers.Diffs{}

	f, err := yaml.Marshal(makePlanSchema(from))
	if err != nil {
		return diffs, err
	}

	t, err := yaml.Marshal(makePlanSchema(to))
	if err != nil {
		return diffs, err
	}

	// Description
	diffs = append(diffs, drivers.Diff{
		From:        "remove or replace",
		To:          "create",
		FromContent: string(f),
		ToContent:   string(t),
	})

	return diffs, nil
}

func (b *Bigquery) Apply(ctx context.Context, from, to *schema.Schema) error {
	f := makeSchema(from)
	t := makeSchema(to)

	ds := b.client.Dataset(b.datasetID)
	md, err := ds.Metadata(ctx)
	if err != nil {
		return err
	}
	mdu := bigquery.DatasetMetadataToUpdate{}

	// dataset.Description
	if f.Desc != t.Desc {
		fmt.Printf("Update: dataset.Description '%s' -> '%s'\n", f.Desc, t.Desc)
		mdu.Description = t.Desc
	}

	// dataset.Labels
	updateLabels(&mdu, "dataset.Labels", f.Labels, t.Labels)

	if _, err := ds.Update(ctx, mdu, md.ETag); err != nil {
		return err
	}

	// tables
	for _, tt := range t.Tables {
		ft, err := f.FindTableByName(tt.Name)
		if err != nil {
			return err
		}

		bt := ds.Table(tt.Name)
		md, err := bt.Metadata(ctx)
		if err != nil {
			return err
		}
		mdu := bigquery.TableMetadataToUpdate{}

		if tt.Desc != ft.Desc {
			fmt.Printf("Update: table.%s.Description '%s' -> '%s'\n", tt.Name, ft.Desc, tt.Desc)
			mdu.Description = tt.Desc
		}
		// table.Labels
		updateLabels(&mdu, fmt.Sprintf("table.%s.Labels", tt.Name), ft.Labels, tt.Labels)

		ts := md.Schema

		// columns
		for _, i := range tt.Columns {
			name := i.Key.(string)
			td := i.Value.(string)
			fd, err := ft.FindColumnDescByName(name)
			if err != nil {
				return err
			}
			if td != fd {
				fmt.Printf("Update: table.%s.%s.Description '%s' -> '%s'\n", tt.Name, name, fd, td)
				if err := setColumnDescription(ts, name, fd, td); err != nil {
					return err
				}
			}
		}

		mdu.Schema = ts

		if _, err := bt.Update(ctx, mdu, md.ETag); err != nil {
			return err
		}
	}

	return nil
}

func setColumnDescription(ts bigquery.Schema, name, fd, td string) error {
	for _, fs := range ts {
		if fs.Name == name {
			fs.Description = td
			return nil
		}
		if strings.Contains(name, ".") && len(fs.Schema) > 0 {
			splited := strings.SplitN(name, ".", 2)
			if fs.Name == splited[0] {
				if err := setColumnDescription(fs.Schema, splited[1], fd, td); err == nil {
					return nil
				}
			}
		}
	}
	return fmt.Errorf("not found column '%s'", name)
}

// keyValueLabels splits labels into BigQuery labels, which tbls represents as
// "key:value", and the rest. A label without ':' is a documentation-only label
// with no BigQuery counterpart.
func keyValueLabels(labels []string) (kv, other []string) {
	for _, l := range labels {
		if strings.Contains(l, ":") {
			kv = append(kv, l)
		} else {
			other = append(other, l)
		}
	}
	return kv, other
}

// labelUpdater is implemented by both bigquery.DatasetMetadataToUpdate and
// bigquery.TableMetadataToUpdate.
type labelUpdater interface {
	SetLabel(name, value string)
	DeleteLabel(name string)
}

func updateLabels(u labelUpdater, target string, from, to []string) {
	from, _ = keyValueLabels(from)
	to, skipped := keyValueLabels(to)
	for _, l := range skipped {
		fmt.Printf("Skip: %s '%s' is not a 'key:value' label\n", target, l)
	}

	create, remove := diffLabels(from, to)
	created := map[string]bool{}
	for _, l := range create {
		key, _ := splitLabel(l)
		created[key] = true
	}
	replaced := map[string]string{}
	for _, l := range remove {
		key, _ := splitLabel(l)
		// The BigQuery client sends null for a deleted key even if the same key
		// is also set, so a key whose value changes must not be deleted.
		if created[key] {
			replaced[key] = l
			continue
		}
		fmt.Printf("Remove: %s '%s' -> ''\n", target, l)
		u.DeleteLabel(key)
	}
	for _, l := range create {
		key, value := splitLabel(l)
		if old, ok := replaced[key]; ok {
			fmt.Printf("Update: %s '%s' -> '%s'\n", target, old, l)
		} else {
			fmt.Printf("Create: %s '' -> '%s'\n", target, l)
		}
		u.SetLabel(key, value)
	}
}

func splitLabel(label string) (key, value string) {
	key, value, _ = strings.Cut(label, ":")
	return key, value
}

func diffLabels(from, to []string) ([]string, []string) {
	create := []string{}
	remove := []string{}

	for _, fl := range from {
		exist := false
		for _, tl := range to {
			if fl == tl {
				exist = true
				break
			}
		}
		if !exist {
			remove = append(remove, fl)
		}
	}

	for _, tl := range to {
		exist := false
		for _, fl := range from {
			if fl == tl {
				exist = true
				break
			}
		}
		if !exist {
			create = append(create, tl)
		}
	}

	return create, remove
}

// makePlanSchema leaves out the labels that Apply skips. makeSchema keeps them
// because Apply needs them to report the skip.
func makePlanSchema(in *schema.Schema) *Schema {
	s := makeSchema(in)
	s.Labels, _ = keyValueLabels(s.Labels)
	for _, t := range s.Tables {
		t.Labels, _ = keyValueLabels(t.Labels)
	}
	return s
}

func makeSchema(in *schema.Schema) *Schema {
	s := Schema{
		Name:   in.Name,
		Desc:   in.Desc,
		Labels: []string{},
		Tables: []*Table{},
	}

	for _, l := range in.Labels {
		s.Labels = append(s.Labels, l.Name)
	}
	sort.Strings(s.Labels)

	for _, t := range in.Tables {
		table := Table{
			Name:    t.Name,
			Desc:    t.Comment,
			Labels:  []string{},
			Columns: yaml.MapSlice{},
		}

		for _, l := range t.Labels {
			table.Labels = append(table.Labels, l.Name)
		}
		sort.Strings(table.Labels)

		for _, c := range t.Columns {
			item := yaml.MapItem{Key: c.Name, Value: c.Comment}
			table.Columns = append(table.Columns, item)
		}

		s.Tables = append(s.Tables, &table)
	}

	return &s
}
