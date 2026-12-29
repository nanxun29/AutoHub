package main

import "testing"

func TestLaunchRoundTrip(t *testing.T) {
	g := exampleLoop("count")
	n := &g.Nodes[3]
	n.Action = "StartApp"
	n.Package = "com.example.app"
	n.Launch = &LaunchOptions{15000, 300, 2, true}
	archive, err := packageWorkflow(g, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := validateArchive(archive); err != nil {
		t.Fatal(err)
	}
	imported, _, err := importWorkflow(archive)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range imported.Nodes {
		if v.ID == n.ID && v.Launch != nil && *v.Launch == *n.Launch && v.Action == "StartApp" {
			return
		}
	}
	t.Fatal("lost launch options")
}
func TestRuntimeCoordinates(t *testing.T) {
	for _, r := range [][4]int{{1080, 2280, 720, 1520}, {1920, 1080, 1280, 720}, {1280, 720, 1280, 720}} {
		p, err := mapScreenPoint(r[0], r[1], r[0]-1, r[1]-1)
		if err != nil || p["maaSize"].([]int)[0] != r[2] || p["maaSize"].([]int)[1] != r[3] || p["maaPoint"].([]int)[0] >= r[2] {
			t.Fatal(r, p, err)
		}
	}
	if _, err := mapScreenPoint(720, 1280, 720, 100); err == nil {
		t.Fatal("accepted out of bounds")
	}
}

func TestVerifyChangeRoundTrip(t *testing.T) {
	g := exampleLoop("count")
	g.Nodes[3].Action = "VerifyChange"
	g.Nodes[3].VerifyMs = 3500
	archive, err := packageWorkflow(g, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := validateArchive(archive); err != nil {
		t.Fatal(err)
	}
	imported, _, err := importWorkflow(archive)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range imported.Nodes {
		if n.ID == "Else" && n.Action == "VerifyChange" && n.VerifyMs == 3500 {
			return
		}
	}
	t.Fatal("missing verification")
}

func TestDisplayRoundTrip(t *testing.T) {
	g := exampleLoop("count")
	g.Manifest.Display = &DisplayConfig{Mode: "force_16_9", Width: 720, Height: 1280, Orientation: "landscape", PreserveNative: true, Density: 240, IgnoreAppOrientation: true}
	archive, err := packageWorkflow(g, nil)
	if err != nil {
		t.Fatal(err)
	}
	imported, _, err := importWorkflow(archive)
	if err != nil {
		t.Fatal(err)
	}
	if imported.Manifest.Display == nil || *imported.Manifest.Display != *g.Manifest.Display {
		t.Fatal("lost display configuration")
	}
	g.Manifest.Display.Density = 655
	if _, err := packageWorkflow(g, nil); err == nil {
		t.Fatal("accepted invalid density")
	}
	g.Manifest.Display.Density = 0
	g.Manifest.Display.Height = 1520
	if _, err := packageWorkflow(g, nil); err == nil {
		t.Fatal("accepted 9:19 as forced 16:9")
	}
}

func TestPostActionValidationRoundTrip(t *testing.T) {
	g := exampleLoop("count")
	n := &g.Nodes[3]
	n.Recognition = "OCR"
	n.Expected = []any{"首页"}
	n.Action = "DoNothing"
	n.Policy = &RecognitionPolicy{Verify: true, Mode: "step", Attempts: 20, Interval: 500, Timeout: 10000, Miss: "stop"}
	archive, err := packageWorkflow(g, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !archiveHasMarker(archive, runtimeMarker) {
		t.Fatal("missing runtime version")
	}
	if _, err := validateArchive(archive); err != nil {
		t.Fatal(err)
	}
	imported, _, err := importWorkflow(archive)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range imported.Nodes {
		if v.ID == n.ID && v.Policy != nil && v.Policy.Verify {
			return
		}
	}
	t.Fatal("missing post action verification")
}
