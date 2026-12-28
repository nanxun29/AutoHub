package main

import (
	"reflect"
	"testing"
)

func TestCoordinateWorkflowRoundTrip(t *testing.T) {
	graph := Workflow{
		Manifest: Manifest{ID: "relative-test", Name: "跨设备测试", Version: "1.0.0", Tasks: []Action{{ID: "main", Name: "任务", Entry: "List"}}},
		Nodes: []WorkflowNode{
			{ID: "List", Recognition: "OCR", Action: "DoNothing", Next: "Scroll", RecognitionOptions: RecognitionOptions{Expected: []any{"列表"}}},
			{ID: "Scroll", Recognition: "DirectHit", Action: "MultiSwipe", Swipes: []WorkflowSwipe{{}}, Next: "Find",
				Coordinates: map[string]RelativePosition{
					"swipes.0.begin": {Mode: "anchor", Orientation: "portrait", Anchor: "List", Values: []float64{.6, .8}},
					"swipes.0.end":   {Mode: "anchor", Orientation: "portrait", Anchor: "List", Values: []float64{.6, .25}},
				}},
			{ID: "Find", Recognition: "OCR", Action: "Click", Coordinates: map[string]RelativePosition{
				"roi": {Mode: "screen", Orientation: "portrait", Values: []float64{.2, .3, .6, .7}},
			}},
		},
	}
	documents, err := exportWorkflowJSON(graph)
	if err != nil {
		t.Fatal(err)
	}
	applied, err := applyWorkflowJSON(graph, false, documents)
	if err != nil || !reflect.DeepEqual(applied.Nodes, graph.Nodes) {
		t.Fatalf("apply coordinates: %v, %+v", err, applied.Nodes)
	}
	data, err := packageWorkflow(applied, nil)
	if err != nil || !archiveNeedsCoordinates(data) {
		t.Fatalf("published adaptive archive did not include the compatibility marker: %v", err)
	}
	imported, _, err := importWorkflow(data)
	if err != nil {
		t.Fatal(err)
	}
	for _, node := range imported.Nodes {
		for _, original := range graph.Nodes {
			if node.ID == original.ID && !reflect.DeepEqual(node.Coordinates, original.Coordinates) {
				t.Fatalf("archive changed coordinates for %s", node.ID)
			}
		}
	}
	graph.Nodes[1].Coordinates["swipes.0.begin"] = RelativePosition{
		Mode: "anchor", Orientation: "portrait", Anchor: "Find", Values: []float64{.6, .8},
	}
	if _, err := compileWorkflow(graph, nil); err == nil {
		t.Fatal("downstream anchors must be rejected")
	}
}
