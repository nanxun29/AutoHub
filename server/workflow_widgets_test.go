package main

import (
	"archive/zip"
	"bytes"
	"reflect"
	"testing"
)

func TestWidgetWorkflowRoundTrip(t *testing.T) {
	selector := WidgetSelector{ResourceID: "com.example.app:id/sign_in", Text: " 登录 ", Package: "com.example.app"}
	testWidgetRoundTrip(t, selector, widgetRecognition)
}

func TestBatchRoundTrip(t *testing.T) {
	testWidgetRoundTrip(t, WidgetSelector{Text: "领取", Strategy: "all", Batch: "dynamic", Limit: 4, Interval: 500, Timeout: 60000}, widgetV2)
}

func TestXPathRoundTrip(t *testing.T) {
	testWidgetRoundTrip(t, WidgetSelector{XPath: "//node[@text='签到']/../node[@clickable='true']"}, widgetV2)
}

func testWidgetRoundTrip(t *testing.T, selector WidgetSelector, expectedName string) {
	t.Helper()
	graph := Workflow{
		Manifest: Manifest{ID: "widget-test", Name: "Android 控件", Version: "1.0.0", Tasks: []Action{{ID: "main", Name: "登录", Entry: "Login"}}},
		Nodes: []WorkflowNode{{ID: "Login", Recognition: "And", Action: "Click", RecognitionOptions: RecognitionOptions{
			Conditions: []RecognitionCondition{{Inline: &WorkflowNode{Recognition: "AndroidWidget", RecognitionOptions: RecognitionOptions{
				WidgetSelector: &selector, ROI: []int{20, 30, 200, 300},
			}}}},
		}}},
	}
	compiled, err := compileWorkflow(graph, nil)
	if err != nil {
		t.Fatal(err)
	}
	widget := compiled["Login"]["all_of"].([]any)[0].(map[string]any)
	if widget["recognition"] != "Custom" || widget["custom_recognition"] != expectedName || widget["custom_recognition_param"] != selector {
		t.Fatalf("incorrect widget pipeline: %#v", widget)
	}
	archive, err := packageWorkflow(graph, nil)
	if err != nil {
		t.Fatal(err)
	}
	if archiveHasMarker(archive, widgetV2Marker) != (expectedName == widgetV2) {
		t.Fatal("wrong V2 marker")
	}
	if !archiveHasMarker(archive, widgetMarker) {
		t.Fatal("archive lacks the nested widget's capability marker")
	}
	if _, err := validateArchive(archive); err != nil {
		t.Fatal(err)
	}
	imported, _, err := importWorkflow(archive)
	if err != nil {
		t.Fatal(err)
	}
	check := func(graph Workflow) {
		t.Helper()
		inline := graph.Nodes[0].Conditions[0].Inline
		if inline.Recognition != "AndroidWidget" || inline.WidgetSelector == nil || *inline.WidgetSelector != selector ||
			!reflect.DeepEqual(inline.ROI, []int{20, 30, 200, 300}) {
			t.Fatalf("widget changed on import: %+v", inline)
		}
	}
	check(imported)
	docs, err := exportWorkflowJSON(graph)
	if err != nil {
		t.Fatal(err)
	}
	edited, err := applyWorkflowJSON(graph, false, docs)
	if err != nil {
		t.Fatal(err)
	}
	check(edited)

	source, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		t.Fatal(err)
	}
	var result bytes.Buffer
	writer := zip.NewWriter(&result)
	for _, file := range source.File {
		if file.Name != widgetMarker {
			if err := writer.Copy(file); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := validateArchive(result.Bytes()); err == nil {
		t.Fatal("accepted a widget archive without its capability marker")
	}
}

func TestWidgetContainerSelector(t *testing.T) {
	if _, err := decodeWidgetSelector([]byte(`{"packageName":"dev.example","className":"android.view.View"}`), false); err != nil {
		t.Fatal(err)
	}
}

func TestInvalidWidgetSelectors(t *testing.T) {
	for _, raw := range []string{`{}`, `{"packageName":"com.example.app"}`, `{"className":"View"}`, `{"text":" "}`, `{"text":null}`,
		`{"text":42}`, `{"text":"OK","match":"regex"}`, `{"text":"OK","text":"Cancel"}`} {
		if _, err := decodeWidgetSelector([]byte(raw), false); err == nil {
			t.Errorf("accepted invalid selector %s", raw)
		}
	}
	if _, err := decodeWidgetSelector([]byte(`{}`), true); err != nil {
		t.Fatalf("cannot keep a draft selector: %v", err)
	}
	if _, err := recognitionFields(WorkflowNode{Recognition: "AndroidWidget", RecognitionOptions: RecognitionOptions{
		WidgetSelector: &WidgetSelector{Text: "OK"}, Inverse: true,
	}}, nil, nil, 0, false); err == nil {
		t.Fatal("accepted an inverted widget match")
	}
}
