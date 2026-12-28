package main

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"
)

func TestInstallSources(t *testing.T) {
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	f, _ := z.Create("AndroidManifest.xml")
	f.Write([]byte("fixture"))
	z.Close()
	apk := WorkflowModel{Kind: "apk", Name: "测试.apk", Content: buf.Bytes(), Size: int64(buf.Len())}
	g := Workflow{Manifest: Manifest{ID: "demo", Name: "Demo", Version: "1.0.0", Tasks: []Action{{ID: "main", Name: "Main", Entry: "Install"}}}, Nodes: []WorkflowNode{{ID: "Install", Recognition: "DirectHit", Action: "InstallApp", Package: "com.example.demo"}}}
	for _, source := range []InstallSource{{Source: "url", URL: "https://example.com/demo.apk", Headers: map[string]string{"X-Test": "1"}, Timeout: 60, Retries: 2}, {Source: "asset", Asset: apk.Name}} {
		g.Nodes[0].Install = &source
		var assets []WorkflowModel
		if source.Source == "asset" {
			assets = append(assets, apk)
		}
		data, err := packageWorkflow(g, nil, assets...)
		if err != nil {
			t.Fatal(err)
		}
		if !archiveHasMarker(data, installMarker) {
			t.Fatal("missing version")
		}
		if _, err := validateArchive(data); err != nil {
			t.Fatal(err)
		}
		got, res, err := importWorkflow(data)
		if err != nil {
			t.Fatal(err)
		}
		if string(encoded(got.Nodes[0].Install)) != string(encoded(source)) || len(res.Models) != len(assets) {
			t.Fatal("source lost")
		}
	}
	for _, bad := range []InstallSource{
		{Source: "asset", Asset: "missing.apk"}, {Source: "asset", Asset: "../a.apk"}, {Source: "url", URL: "http://example.com/demo.apk"},
		{Source: "url", URL: "file:///tmp/test.apk"}, {Source: "url", URL: "https://example.com/demo.apk", Headers: map[string]string{"Host": "other"}},
		{Source: "url", URL: "https://example.com", Retries: 6}, {Source: "url", URL: "https://example.com", SHA256: "bad"},
	} {
		g.Nodes[0].Install = &bad
		if _, err := compileWorkflow(g, nil); err == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
	if err := (&InstallSource{Source: "url", URL: "http://example.com/a.apk", SHA256: strings.Repeat("a", 64)}).validate(false); err != nil {
		t.Fatal(err)
	}
	if validResource("apk", []byte("bad")) {
		t.Fatal("accepted non-apk")
	}
}
