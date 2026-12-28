package main

import (
	"bytes"
	"encoding/json"
	"image"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestInteractiveWorkflowArchiveRoundTrip(t *testing.T) {
	graph := Workflow{
		Manifest: Manifest{ID: "interactive", Name: "Interactive", Version: "1.0.0", Tasks: []Action{{ID: "login", Name: "Login", Entry: "Start"}}},
		Nodes: []WorkflowNode{
			{ID: "Start", Label: "QR", Recognition: "DirectHit", Action: "NotifyQR", Next: "Code", OnError: "Fallback", Intervention: &WorkflowIntervention{Mode: "qr", Receiver: randomID(), Seconds: 120, Wait: true, Region: []float64{.1, .2, .7, .6}}},
			{ID: "Code", Label: "Code", Recognition: "DirectHit", Action: "WaitForOperator", Intervention: &WorkflowIntervention{Mode: "code", Seconds: 90}, OnError: "Fallback"},
			{ID: "Fallback", Label: "Fallback", Recognition: "DirectHit", Action: "DoNothing"},
		},
	}
	archive, err := packageWorkflow(graph, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !archiveHasMarker(archive, interactiveMarker) {
		t.Fatal("missing Android capability marker")
	}
	if _, err = validateArchive(archive); err != nil {
		t.Fatal(err)
	}
	pipeline, err := compileWorkflow(graph, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"Start", "Code"} {
		runtime := pipeline[id]
		if runtime["custom_action"] != interactiveActionName {
			t.Fatalf("not a native action: %v", runtime)
		}
		imported, e := readPipelineNode(id, encoded(runtime), false)
		if e != nil || imported.Intervention == nil || imported.Action != map[string]string{"Start": "NotifyQR", "Code": "WaitForOperator"}[id] {
			t.Fatalf("round trip: %+v %v", imported, e)
		}
	}
	graph.Nodes[0].Intervention.Receiver = ""
	if _, err = compileWorkflow(graph, nil); err == nil {
		t.Fatal("QR receiver should be required")
	}
}

func TestInterventionResolveAndClaimOnce(t *testing.T) {
	gin.SetMode(gin.TestMode)
	app := &server{admin: randomID()}
	device, id := randomID(), randomID()
	token := randomID() + randomID()
	w := &intervention{interventionView: interventionView{ID: id, RunID: randomID(), Mode: "code", State: "pending", Expires: time.Now().Add(time.Minute)}, device: device, token: token, tokenHash: digest(token)}
	app.interactive.waiting = map[string]*intervention{id: w}
	router := gin.New()
	asDevice := func(c *gin.Context) { c.Set("device", c.GetHeader("X-Test-Device")); c.Next() }
	router.POST("/wait/:id", app.resolveIntervention)
	router.GET("/wait/:id", asDevice, app.pollIntervention)
	router.PUT("/wait/:id", asDevice, app.finishIntervention)
	call := func(method, body, bearer, who string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "/wait/"+id, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		req.Header.Set("X-Test-Device", who)
		result := httptest.NewRecorder()
		router.ServeHTTP(result, req)
		if result.Code != want || result.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s got %d %s, want %d", method, result.Code, result.Body.String(), want)
		}
		return result
	}
	call("POST", `{"action":"code","code":"abc012"}`, strings.Repeat("0", 64), "", 404)
	call("POST", `{"action":"continue"}`, token, "", 400)
	reply := call("POST", `{"action":"code","code":"abc012"}`, token, "", 202)
	if strings.Contains(reply.Body.String(), "abc012") {
		t.Fatal("verification code leaked in callback response")
	}
	call("POST", `{"action":"code","code":"abc012"}`, token, "", 409)
	call("GET", "", "", randomID(), 404)
	var action interactiveAction
	if e := json.Unmarshal(call("GET", "", "", device, 200).Body.Bytes(), &action); e != nil || action.Text != "abc012" || action.TTL <= 0 {
		t.Fatalf("invalid action %s %v", action.Kind, e)
	}
	call("GET", "", "", device, 204)
	call("PUT", `{"actionId":"`+action.ID+`","ok":true}`, "", device, 204)
	call("GET", "", "", device, 410)
	call("POST", `{"action":"code","code":"abc012"}`, token, "", 409)
	if w.State != "applied" || w.token != "" || w.action != nil {
		t.Fatal("completion retained transient data")
	}
}

func TestPreviewSessionControlAndRevocation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	app := &server{}
	device, id := randomID(), randomID()
	app.interactive.peers = map[string]*interactivePeer{device: {}}
	router := gin.New()
	router.POST("/devices/:device", app.startPreview)
	router.GET("/devices/:device/:preview", app.readPreview)
	router.DELETE("/devices/:device/:preview", app.endPreview)
	router.PUT("/devices/:device/:preview", func(c *gin.Context) { c.Set("device", c.Param("device")); c.Next() }, app.finishPreview)
	router.POST("/control/:id", app.controlIntervention)
	call := func(method, path, ctype string, body []byte, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, bytes.NewReader(body))
		req.Header.Set("Content-Type", ctype)
		req.Header.Set("X-AutoHub-Width", "137")
		req.Header.Set("X-AutoHub-Height", "205")
		req.Header.Set("X-AutoHub-Rotation", "1")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s = %d %s, want %d", method, path, w.Code, w.Body.String(), want)
		}
		return w
	}
	base := "/devices/" + device
	var session struct{ ID string }
	_ = json.Unmarshal(call(http.MethodPost, base, "", nil, 201).Body.Bytes(), &session)
	call(http.MethodPost, base, "", nil, 409)
	path := base + "/" + session.ID
	call(http.MethodGet, path, "", nil, 202)
	var jpegBytes bytes.Buffer
	if err := jpeg.Encode(&jpegBytes, image.NewRGBA(image.Rect(0, 0, 80, 120)), nil); err != nil {
		t.Fatal(err)
	}
	call(http.MethodPut, path, "image/jpeg", jpegBytes.Bytes(), 204)
	frame := call(http.MethodGet, path, "", nil, 200).Header().Get("X-AutoHub-Frame")
	if frame == "" {
		t.Fatal("missing frame ID")
	}
	call(http.MethodGet, path+"?after="+frame, "", nil, 204)
	app.interactive.waiting = map[string]*intervention{id: {interventionView: interventionView{ID: id, State: "pending", Mode: "manual", Expires: time.Now().Add(time.Minute)}, device: device}}
	body := encoded(map[string]any{"previewId": session.ID, "frameId": frame, "kind": "tap", "x": .5, "y": .35})
	app.interactive.peers[device].preview.latest.Rotation = 2
	call(http.MethodPost, "/control/"+id, "application/json", body, 409)
	app.interactive.peers[device].preview.latest.Rotation = 1
	call(http.MethodPost, "/control/"+id, "application/json", body, 202)
	call(http.MethodDelete, path, "", nil, 204)
	call(http.MethodGet, path, "", nil, 410)
	call(http.MethodPost, "/control/"+id, "application/json", body, 409)
}

func TestWebhookDestinationPolicy(t *testing.T) {
	t.Setenv("AUTOHUB_WEBHOOK_LAN_ALLOW", "192.168.42.5:8080, callback.example:8080")
	for _, input := range []string{"https://example.com/hook", "http://192.168.42.5:8080/hook", "http://callback.example:8080/hook"} {
		if _, err := validateWebhookURL(input); err != nil {
			t.Fatalf("rejected %s", input)
		}
	}
	for _, input := range []string{"http://example.com/hook", "http://192.168.42.5:80/hook", "https://127.0.0.1/hook", "https://169.254.169.254/", "https://[::ffff:127.0.0.1]/", "https://user@example.com/", "https://10.0.0.1/", "file:///dev/null"} {
		if _, err := validateWebhookURL(input); err == nil {
			t.Fatalf("accepted %s", input)
		}
	}
	if webhookIP(netip.MustParseAddr("169.254.169.254"), true, false) || webhookIP(netip.MustParseAddr("8.8.8.8"), true, false) {
		t.Fatal("LAN allowlist allowed metadata or public plaintext")
	}
}
