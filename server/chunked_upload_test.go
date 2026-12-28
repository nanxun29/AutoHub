package main

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestChunkedUploadLifecycle(t *testing.T) {
	gin.SetMode(gin.TestMode)
	s := &server{}
	r := gin.New()
	r.POST("/uploads/init", s.initChunkedUpload)
	r.PUT("/uploads/:id/chunks/:index", s.putChunkedUploadPart)
	r.POST("/uploads/:id/complete", s.completeChunkedUpload)
	r.DELETE("/uploads/:id", s.abortChunkedUpload)

	payload := bytes.Repeat([]byte("AutoHubChunkTest-0123456789\n"), 200)
	sum := sha256.Sum256(payload)
	wantSHA := hex.EncodeToString(sum[:])
	const chunkSize = 1024

	// 1. Init
	initBody, _ := json.Marshal(map[string]any{
		"filename":  "demo.zip",
		"totalSize": len(payload),
		"chunkSize": chunkSize,
		"sha256":    wantSHA,
	})
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/uploads/init", bytes.NewReader(initBody))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("init status=%d body=%s", w.Code, w.Body.String())
	}
	var initResp struct {
		UploadID    string `json:"uploadId"`
		ChunkSize   int64  `json:"chunkSize"`
		TotalChunks int    `json:"totalChunks"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &initResp); err != nil {
		t.Fatalf("decode init: %v", err)
	}
	if initResp.UploadID == "" || initResp.TotalChunks < 2 {
		t.Fatalf("unexpected initResp: %+v", initResp)
	}

	// 2. Upload chunks out-of-order + retry chunk 0
	putChunk := func(idx int, data []byte) {
		t.Helper()
		cw := httptest.NewRecorder()
		creq := httptest.NewRequest(http.MethodPut, "/uploads/"+initResp.UploadID+"/chunks/"+strconv.Itoa(idx), bytes.NewReader(data))
		r.ServeHTTP(cw, creq)
		if cw.Code != 200 {
			t.Fatalf("put chunk %d status=%d body=%s", idx, cw.Code, cw.Body.String())
		}
	}
	for i := initResp.TotalChunks - 1; i >= 0; i-- {
		start := i * chunkSize
		end := start + chunkSize
		if end > len(payload) {
			end = len(payload)
		}
		putChunk(i, payload[start:end])
	}
	// Retry chunk 0
	putChunk(0, payload[:chunkSize])

	// 3. Complete
	compW := httptest.NewRecorder()
	compReq := httptest.NewRequest(http.MethodPost, "/uploads/"+initResp.UploadID+"/complete", nil)
	r.ServeHTTP(compW, compReq)
	if compW.Code != 200 {
		t.Fatalf("complete status=%d body=%s", compW.Code, compW.Body.String())
	}
	var compResp struct {
		UploadID string `json:"uploadId"`
		Size     int64  `json:"size"`
		SHA256   string `json:"sha256"`
		Filename string `json:"filename"`
	}
	if err := json.Unmarshal(compW.Body.Bytes(), &compResp); err != nil {
		t.Fatalf("decode complete: %v", err)
	}
	if compResp.Size != int64(len(payload)) || compResp.SHA256 != wantSHA || compResp.Filename != "demo.zip" {
		t.Fatalf("unexpected complete resp: %+v", compResp)
	}

	// 4. Peek (consume=false) then Consume (consume=true)
	path1, name1, size1, cleanup1, err := acquireChunkedUpload(initResp.UploadID, false)
	if err != nil {
		t.Fatalf("peek failed: %v", err)
	}
	cleanup1()
	if name1 != "demo.zip" || size1 != int64(len(payload)) {
		t.Fatalf("peek mismatch: name=%s size=%d", name1, size1)
	}
	gotBytes, err := os.ReadFile(path1)
	if err != nil || !bytes.Equal(gotBytes, payload) {
		t.Fatalf("assembled content mismatch: err=%v len=%d", err, len(gotBytes))
	}

	path2, _, _, cleanup2, err := acquireChunkedUpload(initResp.UploadID, true)
	if err != nil {
		t.Fatalf("consume failed: %v", err)
	}
	dir := filepath.Dir(path2)
	cleanup2()
	if _, statErr := os.Stat(dir); !os.IsNotExist(statErr) {
		t.Fatalf("expected temp dir %s to be removed after cleanup", dir)
	}

	// Second consume must fail
	if _, _, _, _, err := acquireChunkedUpload(initResp.UploadID, true); err == nil {
		t.Fatalf("expected error on second consume")
	}
}

func TestDecompressGzipBodyMiddleware(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(decompressGzipBody())
	r.PUT("/echo", func(c *gin.Context) {
		var body map[string]any
		if err := c.ShouldBindJSON(&body); err != nil {
			c.JSON(400, gin.H{"error": err.Error()})
			return
		}
		c.JSON(200, body)
	})

	orig := `{"hello":"autohub","count":42}`
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	if _, err := gw.Write([]byte(orig)); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/echo", &buf)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Content-Encoding", "gzip")
	r.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var resp map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal resp: %v", err)
	}
	if resp["hello"] != "autohub" || resp["count"] != float64(42) {
		t.Fatalf("unexpected echo: %+v", resp)
	}
}

func TestPackageWorkflowLargeLabelsSkipsLongZipComment(t *testing.T) {
	// 1200 nodes with ~80-byte labels -> > 96 KB comment (> 65535 ZIP comment limit)
	nodes := make([]WorkflowNode, 0, 1200)
	longLabel := "测试超长节点名称_ABCDEFGHIJKLMNOPQRSTUVWXYZ_0123456789_"
	for i := 0; i < 1200; i++ {
		nodes = append(nodes, WorkflowNode{
			ID:          "n_" + strconv.Itoa(i),
			Label:       longLabel + strconv.Itoa(i),
			Recognition: "DirectHit",
			Action:      "DoNothing",
		})
	}
	g := Workflow{
		Manifest: Manifest{
			ID:      "large-comment-test",
			Name:    "Large Comment Test",
			Version: "1.0.0",
			Tasks:   []Action{{ID: "main", Name: "主任务", Entry: "n_0", Group: "daily"}},
		},
		Nodes: nodes,
	}
	data, err := packageWorkflow(g, nil)
	if err != nil {
		t.Fatalf("packageWorkflow failed on >64KB labels: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("expected non-empty archive")
	}
	if _, err := validateArchive(data); err != nil {
		t.Fatalf("validateArchive failed: %v", err)
	}
}
