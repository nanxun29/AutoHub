package main

import "testing"

func TestTaskRowsSnapshot(t *testing.T) {
	item := Item{Name: "Test", Configuration: Configuration{Count: 2, Vars: map[string]string{"id": "default", "base": "x"}, Rows: []map[string]string{{"id": "01"}, {"id": "02"}}}}
	items, err := appendTaskRows(nil, item, false)
	if err != nil || len(items) != 2 {
		t.Fatal(err)
	}
	item.Configuration.Rows[0]["id"] = "changed"
	item.Configuration.Vars["base"] = "changed"
	for i, want := range []string{"01", "02"} {
		c := items[i].Configuration
		if c.Count != 2 || c.Rows != nil || c.Vars["id"] != want || c.Vars["base"] != "x" {
			t.Fatalf("wrong snapshot %v", c)
		}
	}
	if _, err := appendTaskRows(nil, item, true); err == nil {
		t.Fatal("debug accepted multiple rows")
	}
	if _, err := appendTaskRows(make([]Item, 49), item, false); err == nil {
		t.Fatal("overflow accepted")
	}
	item.Configuration.Rows = []map[string]string{{"bad key": "x"}}
	if err := validateTaskRows(item.Configuration); err == nil {
		t.Fatal("invalid variable accepted")
	}
}
