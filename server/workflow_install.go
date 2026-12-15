package main

import (
	"archive/zip"
	"bytes"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"golang.org/x/net/http/httpguts"
)

const installMarker = "autohub-install-v2.json"
const installHeader = "X-AutoHub-Install"
const installAction = "AutoHubInstallV2"

type InstallSource struct {
	Source  string            `json:"source"`
	URL     string            `json:"url,omitempty"`
	Asset   string            `json:"asset,omitempty"`
	SHA256  string            `json:"sha256,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	Timeout int               `json:"timeoutSeconds,omitempty"`
	Retries int               `json:"retries,omitempty"`
}

var apkFilename = regexp.MustCompile(`^[^/\\:\x00-\x1f]{1,175}\.apk$`)
var apkDigest = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)

func (s *InstallSource) validate(incomplete bool) error {
	if s == nil {
		return nil
	}
	if s.Source == "asset" {
		if s.URL != "" || len(s.Headers) > 0 || s.Timeout != 0 || s.Retries != 0 || (!incomplete && !validModel("apk", s.Asset)) {
			return fmt.Errorf("请选择插件中的 APK 资源")
		}
	} else if s.Source == "url" {
		if s.Asset != "" || s.Timeout < 0 || s.Timeout > 600 || s.Retries < 0 || s.Retries > 5 || len(s.Headers) > 16 {
			return fmt.Errorf("下载参数超限")
		}
		if incomplete {
			return nil
		}
		u, e := url.Parse(s.URL)
		if e != nil || len(s.URL) > 4096 || u.Hostname() == "" || u.User != nil || u.Fragment != "" || (u.Scheme != "https" && u.Scheme != "http") {
			return fmt.Errorf("请输入有效的 HTTP(S) APK 直链")
		}
		if u.Scheme == "http" && (s.SHA256 == "" || len(s.Headers) > 0) {
			return fmt.Errorf("HTTP 下载必须填写 SHA256 且不能携带自定义请求头")
		}
		seen := map[string]bool{}
		for k, v := range s.Headers {
			name := strings.ToLower(k)
			if !httpguts.ValidHeaderFieldName(k) || len(k) > 128 || seen[name] || len(v) > 2048 || strings.IndexFunc(v, func(r rune) bool { return r < 32 || r > 126 }) >= 0 {
				return fmt.Errorf("请求头无效或重复")
			}
			switch name {
			case "host", "content-length", "transfer-encoding", "connection", "proxy-authorization", "upgrade", "range", "accept-encoding":
				return fmt.Errorf("不能覆盖传输请求头")
			}
			seen[name] = true
		}
	} else {
		return fmt.Errorf("未知 APK 来源")
	}
	if !incomplete && s.SHA256 != "" && !apkDigest.MatchString(s.SHA256) {
		return fmt.Errorf("SHA256 应为 64 位十六进制")
	}
	return nil
}

func validResource(kind string, data []byte) bool {
	if kind != "apk" {
		return validONNX(data)
	}
	r, e := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if e != nil {
		return false
	}
	for _, f := range r.File {
		if f.Name == "AndroidManifest.xml" && f.UncompressedSize64 > 0 {
			return true
		}
	}
	return false
}
