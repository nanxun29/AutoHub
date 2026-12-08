package main

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestWorkflowJSONEditing(t *testing.T) {
	graph := Workflow{
		Manifest: Manifest{ID: "editor-test", Version: "1.0.0", Tasks: []Action{{ID: "main", Entry: "Start"}}},
		Nodes: []WorkflowNode{
			{ID: "Start", Label: "保留名称", X: 25, Y: 60, Recognition: "OCR", Action: "DoNothing",
				RecognitionOptions: RecognitionOptions{Expected: []any{"示例(1)"}}},
			{ID: "Swipe", Recognition: "NeuralNetworkDetect", Action: "MultiSwipe", Swipes: []WorkflowSwipe{{}}},
		},
		Viewport: &WorkflowViewport{X: 200, Y: 80, Zoom: 1},
	}
	docs, err := exportWorkflowJSON(graph)
	if err != nil {
		t.Fatal(err)
	}
	docs.Pipeline = strings.Replace(docs.Pipeline, `"recognition": "OCR"`, `"recognition": "OCR", "next": ["End"]`, 1)
	docs.Pipeline = strings.Replace(docs.Pipeline, `"Start": {`, `"End": {"action":"StopTask"}, "Start": {`, 1)
	revised, err := applyWorkflowJSON(graph, true, docs)
	if err != nil {
		t.Fatal(err)
	}
	expectedStart := graph.Nodes[0]
	expectedStart.Next = "End"
	if !reflect.DeepEqual(revised.Nodes[0], expectedStart) || !reflect.DeepEqual(revised.Nodes[1], graph.Nodes[1]) ||
		revised.Nodes[2].ID != "End" || revised.Nodes[2].X == graph.Nodes[0].X || revised.Viewport != graph.Viewport {
		t.Fatalf("round trip lost form settings, layout or node links: %+v", revised)
	}
	if graph.Nodes[0].Next != "" {
		t.Fatal("apply mutated the input graph")
	}
}

func TestWorkflowJSONRejectsInvalidDocuments(t *testing.T) {
	graph := Workflow{
		Manifest: Manifest{ID: "json-edit", Name: "JSON", Version: "1.0.0", Tasks: []Action{{ID: "main", Name: "测试", Entry: "Start"}}},
		Nodes:    []WorkflowNode{{ID: "Start", Recognition: "DirectHit", Action: "DoNothing"}},
	}
	docs, err := exportWorkflowJSON(graph)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name              string
		input             workflowJSONDocuments
		document, message string
		line              int
	}{
		{"syntax", workflowJSONDocuments{"{\n \"Start\": }", docs.Manifest}, "pipeline", "invalid character", 2},
		{"duplicate", workflowJSONDocuments{`{"Start":{"action":"Click","action":"DoNothing"}}`, docs.Manifest}, "pipeline", "重复字段", 0},
		{"unsupported", workflowJSONDocuments{`{"Start":{"pre_delay":100}}`, docs.Manifest}, "pipeline", "pre_delay", 0},
		{"branch", workflowJSONDocuments{`{"Start":{"next":["A","A"]},"A":{}}`, docs.Manifest}, "pipeline", "重复的下一步", 0},
		{"terminal", workflowJSONDocuments{`{"Start":{"action":"StopTask","next":["End"]},"End":{}}`, docs.Manifest}, "pipeline", "终点", 0},
		{"cycle", workflowJSONDocuments{`{"Start":{"next":["Other"]},"Other":{"on_error":["Start"]}}`, docs.Manifest}, "pipeline", "循环连线", 0},
		{"dangling link", workflowJSONDocuments{`{"Start":{"on_error":["Absent"]}}`, docs.Manifest}, "pipeline", "Absent", 0},
		{"dangling entry", workflowJSONDocuments{docs.Pipeline, strings.Replace(docs.Manifest, `"entry": "Start"`, `"entry": "Absent"`, 1)}, "manifest", "tasks[0].entry", 0},
		{"locked ID", workflowJSONDocuments{docs.Pipeline, strings.Replace(docs.Manifest, "json-edit", "another-id", 1)}, "manifest", "不能修改", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := applyWorkflowJSON(graph, true, tc.input)
			var problem *workflowJSONError
			if !errors.As(err, &problem) || problem.Document != tc.document || !strings.Contains(problem.Message, tc.message) || problem.Line != tc.line {
				t.Fatalf("unexpected diagnostic: %#v", err)
			}
		})
	}
}
