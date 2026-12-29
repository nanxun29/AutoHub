package main

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"io/fs"
	"net/http"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func workflowPNG(t *testing.T) []byte {
	t.Helper()
	var body bytes.Buffer
	if err := png.Encode(&body, image.NewRGBA(image.Rect(0, 0, 4, 3))); err != nil {
		t.Fatal(err)
	}
	return body.Bytes()
}

func sampleWorkflow(id string) Workflow {
	return Workflow{
		Manifest: Manifest{ID: id, Name: "在线插件", Version: "1.0.0", Tasks: []Action{{ID: "scan", Name: "扫描", Entry: "Start"}, {ID: "recover", Name: "恢复", Entry: "Recover"}}},
		Viewport: &WorkflowViewport{X: 76, Y: -27, Zoom: 0.8},
		Nodes: []WorkflowNode{
			{ID: "Start", Label: "开始", X: 12.5, Y: 37, Recognition: "DirectHit", Action: "DoNothing", Next: "Match", OnError: "Recover"},
			{ID: "Match", Label: "检查画面", X: 260, Y: 40, Recognition: "TemplateMatch", Template: "button.png", Action: "Click"},
			{ID: "Recover", Label: "恢复", X: 260, Y: 180, Recognition: "DirectHit", Action: "Swipe", Begin: []int{100, 200}, End: []int{240, 250}},
		},
	}
}

func TestWorkflowValidation(t *testing.T) {
	cases := []struct {
		name, errorText string
		change          func(*Workflow)
	}{
		{"missing entry", "入口节点", func(g *Workflow) { g.Manifest.Tasks[0].Entry = "Missing" }},
		{"empty entry", "入口节点", func(g *Workflow) { g.Manifest.Tasks[0].Entry = "" }},
		{"broken edge", "不存在的节点", func(g *Workflow) { g.Nodes[0].Next = "Missing" }},
		{"cycle", "循环", func(g *Workflow) { g.Nodes[2].Next = "Start" }},
		{"missing image", "PNG", func(g *Workflow) { g.Nodes[1].Template = "missing.png" }},
		{"missing click coordinate", "坐标", func(g *Workflow) { g.Nodes[1].Target = []int{12, -1} }},
		{"missing swipe coordinate", "滑动", func(g *Workflow) { g.Nodes[2].End = nil }},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			graph := sampleWorkflow("validation")
			test.change(&graph)
			if err := validateDraft(graph); err != nil {
				t.Fatalf("unfinished workflow must save: %v", err)
			}
			if _, err := compileWorkflow(graph, []WorkflowImage{{Name: "button.png"}}); err == nil || !strings.Contains(err.Error(), test.errorText) {
				t.Fatalf("expected %q, got %v", test.errorText, err)
			}
		})
	}
}

func TestWorkflowActionRoundTrip(t *testing.T) {
	duration, starting := 850, 125
	nodes := []WorkflowNode{
		{ID: "Launch", Recognition: "DirectHit", Action: "StartApp", Package: "com.example.Target", Next: "Hold"},
		{ID: "Hold", Recognition: "DirectHit", Action: "LongPress", Target: []int{100, 200}, Duration: &duration, Next: "Pinch"},
		{ID: "Pinch", Recognition: "DirectHit", Action: "MultiSwipe", Swipes: []WorkflowSwipe{
			{Begin: []int{100, 150}, End: []int{300, 350}, Duration: &duration},
			{Begin: []int{180, 220}, End: []int{380, 420}, Starting: &starting},
		}, Next: "Keys"},
		{ID: "Keys", Recognition: "DirectHit", Action: "ClickKey", KeyCodes: []int{4, 66}, Next: "Type"},
		{ID: "Type", Recognition: "DirectHit", Action: "InputText", InputText: " hello 文字 ", Next: "Close"},
		{ID: "Close", Recognition: "DirectHit", Action: "StopApp", Package: "com.example.Target", Next: "Done"},
		{ID: "Done", Recognition: "DirectHit", Action: "StopTask"},
	}
	graph := Workflow{
		Manifest: Manifest{ID: "actions", Name: "Actions", Version: "1.0.0", Tasks: []Action{{ID: "main", Name: "Main", Entry: "Launch"}}},
		Nodes:    nodes,
	}
	data, err := packageWorkflow(graph, nil)
	if err != nil {
		t.Fatal(err)
	}
	converted, _, err := importWorkflow(data)
	if err != nil {
		t.Fatal(err)
	}
	got, err := compileWorkflow(converted, nil)
	if err != nil {
		t.Fatal(err)
	}
	want, err := compileWorkflow(graph, nil)
	if err != nil || !reflect.DeepEqual(want, got) {
		t.Fatalf("action parameters changed after round trip: %v, %v", got, err)
	}
	if !reflect.DeepEqual(got["Keys"]["key"], []int{4, 66}) || got["Type"]["input_text"] != " hello 文字 " ||
		got["Launch"]["package"] != "com.example.Target" || !reflect.DeepEqual(got["Pinch"]["swipes"], nodes[2].Swipes) {
		t.Fatalf("unexpected Pipeline fields: %v", got)
	}
	singleKey, err := importNode("Key", []byte(`{"action":"ClickKey","key":4}`))
	if err != nil || !reflect.DeepEqual(singleKey.KeyCodes, []int{4}) {
		t.Fatalf("could not import a single key: %+v, %v", singleKey, err)
	}
	if _, err := importNode("Pinch", []byte(`{"action":"MultiSwipe","swipes":[{"begin":[1,2],"end":[2,3],"pressure":2}]}`)); err == nil ||
		!strings.Contains(err.Error(), "swipes[0]") || !strings.Contains(err.Error(), "pressure") {
		t.Fatalf("missing unsupported track field details: %v", err)
	}
}

func TestWorkflowActionValidation(t *testing.T) {
	for _, test := range []struct {
		action string
		node   WorkflowNode
		error  string
	}{
		{"StartApp", WorkflowNode{}, "包名"},
		{"StopApp", WorkflowNode{Package: "com.example/.Activity"}, "包名"},
		{"ClickKey", WorkflowNode{KeyCodes: []int{4, 0}}, "键码"},
		{"InputText", WorkflowNode{}, "文本"},
		{"MultiSwipe", WorkflowNode{Swipes: []WorkflowSwipe{{Begin: []int{2, 3}}}}, "第 1 条轨迹"},
		{"StopTask", WorkflowNode{Next: "Another"}, "终点"},
		{"StopTask", WorkflowNode{OnError: "Another"}, "终点"},
	} {
		node := test.node
		node.ID, node.Action, node.Recognition = "Node", test.action, "DirectHit"
		if _, err := nodePipeline(node, nil, nil); err == nil || !strings.Contains(err.Error(), test.error) {
			t.Errorf("%s: expected %q, got %v", test.action, test.error, err)
		}
	}
}

func workflowArchive(t *testing.T, manifest Manifest, pipeline []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	writer := zip.NewWriter(&buf)
	for name, content := range map[string][]byte{"plugin.json": encoded(manifest), "pipeline/custom.json": pipeline} {
		file, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestWorkflowImportIncompatible(t *testing.T) {
	manifest := Manifest{ID: "incompatible", Name: "Incompatible", Version: "1.0.0", Tasks: []Action{{ID: "main", Name: "主任务", Entry: "Start"}}}
	for _, test := range []struct{ pipeline, diagnostic string }{
		{`{"Start":{"action":"Screencap"}}`, "pipeline/custom.json · Start：action"},
		{`{"Start":{"pre_delay":500}}`, "pre_delay"},
		{`{"Start":{"next":[{"name":"A","jump_back":true}]},"A":{}}`, "next"},
		{`{"Start":{"next":"Start"}}`, "循环"},
		{`{"Start":{},"Start":{"action":"Click"}}`, "重复字段"},
	} {
		_, _, err := importWorkflow(workflowArchive(t, manifest, []byte(test.pipeline)))
		if err == nil || !strings.Contains(err.Error(), test.diagnostic) {
			t.Errorf("expected %q for %s, got %v", test.diagnostic, test.pipeline, err)
		}
	}
}

func testWorkflowAPI(t *testing.T, request func(string, string, any, string, int) []byte, hostURL, deviceToken string, pub ed25519.PublicKey, app *server) {
	t.Helper()
	graph := sampleWorkflow("workflow-" + randomID()[:8])
	endpoint := "/plugins/" + graph.Manifest.ID + "/workflow"
	read := func(body []byte) workflowView {
		t.Helper()
		var view workflowView
		if err := json.Unmarshal(body, &view); err != nil {
			t.Fatal(err)
		}
		return view
	}
	// A device credential cannot use any of the management endpoints.
	for _, operation := range []struct{ method, path string }{
		{"GET", ""}, {"PUT", ""}, {"POST", "/convert"}, {"POST", "/validate"}, {"POST", "/publish"}, {"POST", "/images"}, {"GET", "/images"}, {"DELETE", "/images"},
	} {
		req := httptestRequest(t, hostURL+"/api/v1"+endpoint+operation.path, operation.method, deviceToken)
		if req != 401 {
			t.Fatalf("%s %s accepted device credential: %d", operation.method, operation.path, req)
		}
	}
	for _, route := range []string{"export", "apply"} {
		if code := httptestRequest(t, hostURL+"/api/v1/workflows/json/"+route, "POST", deviceToken); code != 401 {
			t.Fatalf("workflow JSON %s accepted device credential: %d", route, code)
		}
	}
	var documents workflowJSONDocuments
	if err := json.Unmarshal(request("POST", "/workflows/json/export", graph, "", 200), &documents); err != nil {
		t.Fatal(err)
	}
	var revised Workflow
	if err := json.Unmarshal(request("POST", "/workflows/json/apply", map[string]any{
		"graph": graph, "locked": false, "manifest": strings.Replace(documents.Manifest, graph.Manifest.Name, "JSON 编辑后", 1),
		"pipeline": documents.Pipeline,
	}, "", 200), &revised); err != nil {
		t.Fatal(err)
	}
	if revised.Manifest.Name != "JSON 编辑后" || !reflect.DeepEqual(revised.Nodes, graph.Nodes) {
		t.Fatalf("JSON apply lost editor data: %+v", revised)
	}
	graph = revised
	submitted := func(revision int64) workflowView {
		return read(request("PUT", endpoint, workflowView{Workflow: graph, Revision: revision}, "", 200))
	}
	draft := submitted(0)
	if !reflect.DeepEqual(draft.Workflow, graph) {
		t.Fatalf("save changed graph: %+v", draft)
	}
	request("PUT", endpoint, workflowView{Workflow: graph}, "", 409)
	revision := func() map[string]int64 { return map[string]int64{"revision": draft.Revision} }
	request("POST", endpoint+"/validate", revision(), "", 400)
	imageURL := func() string {
		return endpoint + "/images?name=button.png&revision=" + strconv.FormatInt(draft.Revision, 10)
	}
	pngBytes := workflowPNG(t)
	request("POST", imageURL(), []byte("fake PNG"), "", 400)
	draft = read(request("POST", imageURL(), pngBytes, "", 200))
	beforeReload := draft
	draft = read(request("GET", endpoint, nil, "", 200))
	if !reflect.DeepEqual(draft, beforeReload) || len(draft.Images) != 1 || draft.Images[0].Width != 4 {
		t.Fatalf("reload changed draft: %+v", draft)
	}
	if actual := request("GET", imageURL(), nil, "", 200); !bytes.Equal(actual, pngBytes) {
		t.Fatal("preview bytes changed")
	}
	request("DELETE", imageURL(), nil, "", 409)
	request("PUT", endpoint, workflowView{Workflow: graph, Revision: 1}, "", 409)
	request("POST", endpoint+"/validate", revision(), "", 204)
	var version Version
	if err := json.Unmarshal(request("POST", endpoint+"/publish", revision(), "", 201), &version); err != nil {
		t.Fatal(err)
	}
	request("POST", endpoint+"/publish", revision(), "", 400)
	releasePath := "/plugins/" + graph.Manifest.ID + "/versions/" + version.Version
	forkID := "fork-" + randomID()[:8]
	fork := map[string]string{"id": forkID}
	request("POST", releasePath+"/fork", fork, "", 404)
	request("PUT", releasePath+"/sharing", map[string]bool{"shared": true}, "", 200)
	copyView := read(request("POST", releasePath+"/fork", fork, "", 201))
	if copyView.Manifest.ID != forkID || len(copyView.Images) != 1 || len(copyView.Nodes) != len(graph.Nodes) {
		t.Fatalf("fork missing assets or nodes: %+v", copyView)
	}
	request("POST", releasePath+"/fork", fork, "", 409)
	request("PUT", releasePath+"/sharing", map[string]bool{"shared": false}, "", 200)
	request("POST", releasePath+"/fork", fork, "", 404)
	if !bytes.Equal(request("GET", "/plugins/"+forkID+"/workflow/images?name=button.png", nil, "", 200), pngBytes) {
		t.Fatal("unsharing broke pinned copy")
	}
	for _, kind := range []string{"agent", "events", "runs", "commands"} {
		request("GET", "/activity?kind="+kind, nil, "", 200)
	}
	request("GET", "/activity?kind=invalid", nil, "", 400)
	request("POST", endpoint+"/convert", map[string]string{"version": version.Version}, "", 409)
	download := request("GET", "/device/plugins/"+graph.Manifest.ID+"/"+version.Version, nil, deviceToken, 200)
	signature, err := base64.StdEncoding.DecodeString(version.Signature)
	if err != nil || !ed25519.Verify(pub, download, signature) {
		t.Fatal("invalid published signature")
	}
	zipReader, err := zip.NewReader(bytes.NewReader(download), int64(len(download)))
	if err != nil {
		t.Fatal(err)
	}
	exported, err := exportWorkflowJSON(graph)
	if err != nil {
		t.Fatal(err)
	}
	for name, document := range map[string]string{"pipeline/workflow.json": exported.Pipeline, "plugin.json": exported.Manifest} {
		content, err := fs.ReadFile(zipReader, name)
		if err != nil || !sameWorkflowJSON(content, []byte(document)) {
			t.Fatalf("published JSON differs from editor: %s (%v)", name, err)
		}
	}
	published, assets, err := importWorkflow(download)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(published.Manifest, graph.Manifest) || len(assets.Images) != 1 || !bytes.Equal(assets.Images[0].Content, pngBytes) {
		t.Fatal("published manifest or image differs")
	}
	expectedLabels := make(map[string]string, len(graph.Nodes))
	for _, node := range graph.Nodes {
		expectedLabels[node.ID] = node.Label
	}
	for _, node := range published.Nodes {
		if node.Label != expectedLabels[node.ID] {
			t.Fatalf("signed package changed the display name of %s: %q", node.ID, node.Label)
		}
		if node.ID == "Start" && (node.Next != "Match" || node.OnError != "Recover") {
			t.Fatalf("unexpected branch: %+v", node)
		}
	}
	graph.Nodes[1].Template = ""
	draft = submitted(draft.Revision)
	previous := draft.Revision
	draft = read(request("DELETE", imageURL(), nil, "", 200))
	request("GET", endpoint+"/history", nil, "", 200)
	request("POST", endpoint+"/restore", map[string]int64{"revision": previous, "target": previous}, "", 409)
	draft = read(request("POST", endpoint+"/restore", map[string]int64{"revision": draft.Revision, "target": previous}, "", 200))
	if len(draft.Images) != 1 || !bytes.Equal(request("GET", imageURL(), nil, "", 200), pngBytes) {
		t.Fatal("restore lost PNG")
	}
	draft = read(request("POST", endpoint+"/restore", map[string]int64{"revision": draft.Revision, "target": previous + 1}, "", 200))
	if len(draft.Images) != 0 {
		t.Fatal("restore retained incorrect images")
	}

	fixture, err := os.ReadFile("../examples/fixture-a/plugin.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixtureManifest Manifest
	if err := json.Unmarshal(fixture, &fixtureManifest); err != nil {
		t.Fatal(err)
	}
	fixturePipeline, err := os.ReadFile("../examples/fixture-a/pipeline/audit.json")
	if err != nil {
		t.Fatal(err)
	}
	fixtureManifest.ID = "fixture-a-" + randomID()[:8]
	archive := workflowArchive(t, fixtureManifest, fixturePipeline)
	request("POST", "/plugins/import", archive, "", 201)
	endpoint = "/plugins/" + fixtureManifest.ID + "/workflow"
	converted := read(request("POST", endpoint+"/convert", map[string]string{"version": fixtureManifest.Version}, "", 201))
	if !reflect.DeepEqual(converted.Manifest.Tasks, fixtureManifest.Tasks) || len(converted.Nodes) != 2 || converted.Nodes[0].Next != "HitAudit" ||
		converted.Nodes[0].Action != "StartApp" || converted.Nodes[0].Package != "dev.autohub.fixture" ||
		converted.Nodes[1].Recognition != "ColorMatch" || converted.Nodes[1].Action != "Click" || converted.Nodes[1].Count == nil || *converted.Nodes[1].Count != 500 {
		t.Fatalf("converted fixture lost behavior: %+v", converted)
	}
	graph = converted.Workflow
	graph.Manifest.Version = "1.2.0"
	draft = submitted(converted.Revision)
	request("POST", endpoint+"/publish", revision(), "", 201)
	unsupported := workflowArchive(t, Manifest{ID: graph.Manifest.ID, Name: "巡检", Version: "2.0.0", Tasks: graph.Manifest.Tasks},
		[]byte(`{"Audit":{"pre_delay":150}}`))
	request("POST", "/plugins/import", unsupported, "", 201)
	request("POST", endpoint+"/convert", map[string]string{"version": "2.0.0"}, "", 409)
	unchanged := read(request("GET", endpoint, nil, "", 200))
	if !reflect.DeepEqual(unchanged, draft) {
		t.Fatal("import overwrote existing online draft")
	}

	upstream := "/plugins/" + fixtureManifest.ID + "/upstream"
	request("POST", upstream, map[string]any{"op": "bind", "revision": draft.Revision, "url": "owner/repo", "format": "mfw"}, "", 200)
	request("POST", upstream, map[string]any{"op": "version", "revision": draft.Revision, "version": fixtureManifest.Version}, "", 200)
	request("POST", upstream, map[string]any{"op": "version", "revision": draft.Revision, "version": fixtureManifest.Version}, "", 409)
	if state := request("GET", upstream, nil, "", 200); !bytes.Contains(state, []byte("owner/repo")) || !bytes.Contains(state, []byte("恢复 v")) {
		t.Fatal(string(state))
	}
	request("POST", upstream, map[string]any{"op": "unbind", "revision": draft.Revision + 1}, "", 200)
	restored := read(request("POST", endpoint+"/restore", map[string]any{"revision": draft.Revision + 1, "target": draft.Revision, "upstream": true}, "", 200))
	if !reflect.DeepEqual(restored.Workflow, draft.Workflow) || !bytes.Contains(request("GET", upstream, nil, "", 200), []byte("owner/repo")) {
		t.Fatal("upstream rollback failed")
	}

	var preview struct {
		Token   string
		Changes []sourceChange
	}
	rev := restored.Revision
	if err := json.Unmarshal(request("POST", upstream, map[string]any{"op": "check", "revision": rev}, "", 200), &preview); err != nil || len(preview.Changes) == 0 {
		t.Fatal(err, preview)
	}
	choices := map[string]string{}
	for _, c := range preview.Changes {
		choices[c.Key] = "remote"
	}
	apply := map[string]any{"op": "apply", "revision": rev, "token": "stale", "choices": choices}
	request("POST", upstream, apply, "", 409)
	apply["token"] = preview.Token
	request("POST", upstream, apply, "", 200)
	synced := read(request("GET", endpoint, nil, "", 200))
	if len(synced.Subflows) == 0 || len(synced.Images) == 0 {
		t.Fatal("missing synced assets")
	}
	if err := json.Unmarshal(request("POST", upstream, map[string]any{"op": "check", "revision": synced.Revision}, "", 200), &preview); err != nil || len(preview.Changes) != 0 {
		t.Fatal(err, preview)
	}
	undo := read(request("POST", endpoint+"/restore", map[string]any{"revision": synced.Revision, "target": rev, "upstream": true}, "", 200))
	if len(undo.Images) != len(restored.Images) || !reflect.DeepEqual(undo.Workflow, restored.Workflow) {
		t.Fatal("failed to undo upstream import")
	}
	testUpstreamAI(t, app, undo, choices)

	invalidID := "unsupported-" + randomID()[:8]
	invalidManifest := Manifest{ID: invalidID, Name: "Unsupported", Version: "1.0.0", Tasks: []Action{{ID: "main", Name: "主任务", Entry: "Start"}}}
	request("POST", "/plugins/import", workflowArchive(t, invalidManifest, []byte(`{"Start":{"pre_delay":100}}`)), "", 201)
	endpoint = "/plugins/" + invalidID + "/workflow"
	problem := request("POST", endpoint+"/convert", map[string]string{"version": "1.0.0"}, "", 400)
	if !bytes.Contains(problem, []byte("pre_delay")) {
		t.Fatalf("missing conversion diagnostic: %s", problem)
	}
	request("GET", endpoint, nil, "", 404)
}

func httptestRequest(t *testing.T, url, method, token string) int {
	t.Helper()
	req, err := http.NewRequest(method, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode
}
