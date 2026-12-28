package main

import (
	"bytes"
	"encoding/json"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func recognitionFixture(id string) (Workflow, []WorkflowImage, []WorkflowModel) {
	detect := WorkflowNode{Recognition: "NeuralNetworkDetect", RecognitionOptions: RecognitionOptions{
		Model: "yolo.onnx", Expected: []any{float64(1), "target"}, Labels: []string{"other", "target"},
	}}
	graph := Workflow{
		Manifest: Manifest{ID: id, Name: "识别测试", Version: "1.0.0", Tasks: []Action{{ID: "main", Name: "识别", Entry: "Group"}}},
		Nodes: []WorkflowNode{
			{ID: "Group", Recognition: "And", Action: "Click", RecognitionOptions: RecognitionOptions{Conditions: []RecognitionCondition{
				{Alias: "文字", Inline: &WorkflowNode{Recognition: "OCR", RecognitionOptions: RecognitionOptions{Expected: []any{"登录(1)"}, ROI: []int{0, 0, 400, 250}}}},
				{Node: "GroupOr"},
			}}},
			{ID: "GroupOr", Recognition: "Or", Action: "DoNothing", RecognitionOptions: RecognitionOptions{Conditions: []RecognitionCondition{
				{Inline: &detect},
				{Inline: &WorkflowNode{Recognition: "FeatureMatch", RecognitionOptions: RecognitionOptions{Templates: []string{"target.png", "alternate.png"}, Detector: "ORB"}}},
			}}},
			{ID: "Classifier", Recognition: "NeuralNetworkClassify", Action: "DoNothing", RecognitionOptions: RecognitionOptions{Model: "class.onnx", Expected: []any{float64(0)}}},
			{ID: "Android", Recognition: "Custom", Action: "DoNothing", RecognitionOptions: RecognitionOptions{CustomRecognition: androidRecognition}},
		},
	}
	images := []WorkflowImage{{Name: "target.png"}, {Name: "alternate.png"}}
	models := []WorkflowModel{{Kind: "classify", Name: "class.onnx", Content: modelProto('c'), Size: 7}, {Kind: "detect", Name: "yolo.onnx", Content: modelProto('d'), Size: 7}}
	return graph, images, models
}

func modelProto(name byte) []byte {
	return []byte{0x08, 0x08, 0x3a, 0x03, 0x12, 0x01, name}
}

func TestWorkflowRecognitionRoundTrip(t *testing.T) {
	graph, images, models := recognitionFixture("recognition-tests")
	png := workflowPNG(t)
	for i := range images {
		images[i].Content = png
	}
	compiled, err := compileWorkflow(graph, images, models...)
	if err != nil {
		t.Fatal(err)
	}
	group := compiled["Group"]["all_of"].([]any)
	match := group[0].(map[string]any)
	if !reflect.DeepEqual(match["expected"], []string{`登录\(1\)`}) || match["sub_name"] != "文字" || group[1] != "GroupOr" {
		t.Fatalf("invalid encoded OCR and combination: %v", group)
	}
	if compiled["Android"]["custom_recognition"] != androidRecognition {
		t.Fatal("built-in callback name missing")
	}
	data, err := packageWorkflow(graph, images, models...)
	if err != nil {
		t.Fatal(err)
	}
	converted, assets, err := importWorkflow(data)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := compileWorkflow(converted, assets.Images, assets.Models...)
	if err != nil || !reflect.DeepEqual(compiled, restored) {
		t.Fatalf("failed to preserve recognition: %v %v", restored, err)
	}
	for i, model := range assets.Models {
		if model.Name != models[i].Name || !bytes.Equal(model.Content, models[i].Content) {
			t.Fatalf("invalid model round trip: %+v", model)
		}
	}
	for _, testcase := range []struct {
		label, diagnostic string
		mutate            func(*Workflow)
	}{
		{"cycle", "循环识别引用", func(g *Workflow) { g.Nodes[1].Conditions[1] = RecognitionCondition{Node: "Group"} }},
		{"missing node", "识别节点", func(g *Workflow) { g.Nodes[0].Conditions[1].Node = "Missing" }},
		{"missing image", "alternate", func(g *Workflow) { g.Nodes[1].Conditions[1].Inline.Templates[1] = "alternate-missing.png" }},
		{"wrong model kind", "分类", func(g *Workflow) { g.Nodes[2].Model = "yolo.onnx" }},
		{"unknown custom", "CheckIsAndroid", func(g *Workflow) { g.Nodes[3].CustomRecognition = "Missing" }},
	} {
		t.Run(testcase.label, func(t *testing.T) {
			broken, images, models := recognitionFixture("invalid-reco")
			testcase.mutate(&broken)
			if _, err := compileWorkflow(broken, images, models...); err == nil || !strings.Contains(err.Error(), testcase.diagnostic) {
				t.Fatalf("expected %q, got %v", testcase.diagnostic, err)
			}
		})
	}
}

// Runs against the isolated PostgreSQL database and authenticated HTTP test server.
func testWorkflowModelAPI(t *testing.T, request func(string, string, any, string, int) []byte) {
	t.Helper()
	id := "model-" + randomID()[:8]
	endpoint := "/plugins/" + id + "/workflow"
	graph := Workflow{Manifest: Manifest{ID: id, Name: "Model API", Version: "1.0.0", Tasks: []Action{{ID: "main", Name: "识别", Entry: "Group"}}},
		Nodes: []WorkflowNode{{ID: "Group", Recognition: "Or", Action: "DoNothing", RecognitionOptions: RecognitionOptions{
			Conditions: []RecognitionCondition{{Inline: &WorkflowNode{Recognition: "NeuralNetworkDetect", RecognitionOptions: RecognitionOptions{Model: "device.onnx"}}}},
		}}}}
	read := func(body []byte) workflowView {
		t.Helper()
		var view workflowView
		if err := json.Unmarshal(body, &view); err != nil {
			t.Fatal(err)
		}
		return view
	}
	form := func(revision int64) workflowView { return workflowView{Workflow: graph, Revision: revision} }
	initial := read(request("PUT", endpoint, form(0), "", 200))
	address := func(revision int64, kind string) string {
		return endpoint + "/models?" + url.Values{"revision": {strconv.FormatInt(revision, 10)}, "kind": {kind}, "name": {"device.onnx"}}.Encode()
	}
	model := modelProto('r')
	request("POST", address(initial.Revision, "detect"), []byte("not ONNX"), "", 400)
	request("POST", address(initial.Revision, "detect"), []byte{0x08, 0x08, 0x3a, 0x04, 0x2a, 0x02, 0x70, 0x01}, "", 400)
	request("POST", endpoint+"/validate", map[string]int64{"revision": initial.Revision}, "", 400)
	wrong := read(request("POST", address(initial.Revision, "classify"), model, "", 200))
	request("POST", endpoint+"/validate", map[string]int64{"revision": wrong.Revision}, "", 400)
	saved := read(request("POST", address(wrong.Revision, "detect"), model, "", 200))
	if len(saved.Models) != 2 || saved.Revision != wrong.Revision+1 || saved.Models[1].Size != int64(len(model)) || saved.Models[1].Content != nil {
		t.Fatalf("invalid model list: %+v", saved.Models)
	}
	request("DELETE", address(wrong.Revision, "detect"), nil, "", 409)
	response := request("DELETE", address(saved.Revision, "detect"), nil, "", 409)
	if !bytes.Contains(response, []byte("Group")) {
		t.Fatalf("missing inline reference location: %s", response)
	}
	request("POST", endpoint+"/validate", map[string]int64{"revision": saved.Revision}, "", 204)
	request("POST", endpoint+"/publish", map[string]int64{"revision": saved.Revision}, "", 201)
	reloaded := read(request("GET", endpoint, nil, "", 200))
	if !reflect.DeepEqual(saved, reloaded) {
		t.Fatal("saved models did not survive reload")
	}
	deleted := read(request("DELETE", address(saved.Revision, "classify"), nil, "", 200))
	if len(deleted.Models) != 1 || deleted.Models[0].Kind != "detect" {
		t.Fatal("deleting unreferenced model removed the wrong type")
	}
}
