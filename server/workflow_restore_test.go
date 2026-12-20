package main

import "testing"

func TestForegroundRecovery(t *testing.T) {
	g := exampleLoop("count")
	g.Nodes[3].Action = "RestoreApp"
	g.Nodes[3].Package = "com.example.app"
	archive, err := packageWorkflow(g, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !archiveHasMarker(archive, restoreAppMarker) {
		t.Fatal("missing capability")
	}
	if _, err := validateArchive(archive); err != nil {
		t.Fatal(err)
	}
	imported, _, err := importWorkflow(archive)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range imported.Nodes {
		if n.ID == "Else" && n.Action == "RestoreApp" && n.Package == "com.example.app" {
			return
		}
	}
	t.Fatal("lost restore action")
}

func TestDisabledRestoreNeedsNoCapability(t *testing.T) {
	g := exampleLoop("count")
	g.Nodes[3].Action = "RestoreApp"
	g.Nodes[3].Package = "com.example.app"
	g.Nodes[3].Disabled = true
	archive, err := packageWorkflow(g, nil)
	if err != nil {
		t.Fatal(err)
	}
	if archiveHasMarker(archive, restoreAppMarker) {
		t.Fatal("disabled action requires restore capability")
	}
	if _, err := validateArchive(archive); err != nil {
		t.Fatal(err)
	}
}
