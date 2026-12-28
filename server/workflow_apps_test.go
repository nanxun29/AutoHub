package main

import "testing"

func TestAppTestActions(t *testing.T) {
	for _, op := range []string{"InstallApp", "UninstallApp", "ClearAppData", "CheckAppInstalled"} {
		graph := Workflow{Manifest: Manifest{ID: "apptest", Name: "App", Version: "1.0.0", Tasks: []Action{{ID: "main", Name: "Main", Entry: "Test"}}}, Nodes: []WorkflowNode{{ID: "Test", Recognition: "DirectHit", Action: op, Package: "com.example.demo"}}}
		data, err := packageWorkflow(graph, nil)
		if err != nil || !archiveHasMarker(data, appTestMarker) {
			t.Fatalf("%s package: %v", op, err)
		}
		if _, err := validateArchive(data); err != nil {
			t.Fatal(err)
		}
		got, _, err := importWorkflow(data)
		if err != nil || len(got.Nodes) != 1 || got.Nodes[0].Action != op || got.Nodes[0].Package != "com.example.demo" {
			t.Fatalf("%s roundtrip: %+v %v", op, got, err)
		}
		for _, bad := range []string{"", "dev.autohub.app", "bad name", "../demo.apk"} {
			graph.Nodes[0].Package = bad
			if _, err := compileWorkflow(graph, nil); err == nil {
				t.Fatalf("accepted %q", bad)
			}
		}
	}
	for _, params := range []string{`{"operation":"Shell","package":"com.example.demo"}`, `{"operation":"InstallApp","package":"com.example.demo","path":"/tmp/x"}`} {
		if _, err := importNode("Bad", []byte(`{"action":"Custom","custom_action":"AutoHubAppTestV1","custom_action_param":`+params+`}`)); err == nil {
			t.Fatal("unexpected params accepted")
		}
	}
}
