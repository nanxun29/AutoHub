package main

import (
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

const (
	chunkedUploadTTL         = 30 * time.Minute
	chunkedUploadDefaultSize = 2 << 20  // 2 MiB
	chunkedUploadMaxChunk    = 16 << 20 // 16 MiB per chunk
	chunkedUploadMaxChunks   = 20000
)

type chunkedUploadSession struct {
	ID            string
	Filename      string
	TotalSize     int64
	ChunkSize     int64
	TotalChunks   int
	ExpectedSHA   string
	Dir           string
	AssembledPath string
	AssembledSize int64
	AssembledSHA  string
	Completed     bool
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

var chunkedUploads = struct {
	sync.Mutex
	items map[string]*chunkedUploadSession
}{items: map[string]*chunkedUploadSession{}}

func cleanupExpiredChunkedUploadsLocked(now time.Time) {
	for id, sess := range chunkedUploads.items {
		if now.Sub(sess.UpdatedAt) > chunkedUploadTTL {
			_ = os.RemoveAll(sess.Dir)
			delete(chunkedUploads.items, id)
		}
	}
}

// decompressGzipBody transparently decompresses requests with Content-Encoding: gzip.
func decompressGzipBody() gin.HandlerFunc {
	return func(c *gin.Context) {
		if strings.EqualFold(strings.TrimSpace(c.GetHeader("Content-Encoding")), "gzip") && c.Request.Body != nil {
			orig := c.Request.Body
			gr, err := gzip.NewReader(orig)
			if err != nil {
				fail(c, 400, "gzip 请求体格式无效")
				return
			}
			c.Request.Body = &gzipReadCloser{Reader: gr, orig: orig}
			c.Request.Header.Del("Content-Encoding")
			c.Request.ContentLength = -1
			defer c.Request.Body.Close()
		}
		c.Next()
	}
}

type gzipReadCloser struct {
	*gzip.Reader
	orig io.Closer
}

func (g *gzipReadCloser) Close() error {
	err1 := g.Reader.Close()
	err2 := g.orig.Close()
	if err1 != nil {
		return err1
	}
	return err2
}

// POST /api/v1/uploads/init
func (s *server) initChunkedUpload(c *gin.Context) {
	noStore(c)
	var input struct {
		Filename   string `json:"filename"`
		TotalSize  int64  `json:"totalSize"`
		ChunkSize  int64  `json:"chunkSize"`
		SHA256     string `json:"sha256"`
	}
	if !bind(c, &input) {
		return
	}
	if input.TotalSize <= 0 {
		fail(c, 400, "文件大小必须大于 0")
		return
	}
	chunkSize := input.ChunkSize
	if chunkSize <= 0 {
		chunkSize = chunkedUploadDefaultSize
	}
	if chunkSize > chunkedUploadMaxChunk {
		chunkSize = chunkedUploadMaxChunk
	}
	totalChunks := int((input.TotalSize + chunkSize - 1) / chunkSize)
	if totalChunks <= 0 || totalChunks > chunkedUploadMaxChunks {
		fail(c, 400, "分片数量无效")
		return
	}
	id := randomID()
	dir, err := os.MkdirTemp("", "autohub-upload-"+id+"-")
	if err != nil {
		internal(c, err)
		return
	}
	now := time.Now()
	sess := &chunkedUploadSession{
		ID:          id,
		Filename:    filepath.Base(strings.TrimSpace(input.Filename)),
		TotalSize:   input.TotalSize,
		ChunkSize:   chunkSize,
		TotalChunks: totalChunks,
		ExpectedSHA: strings.ToLower(strings.TrimSpace(input.SHA256)),
		Dir:         dir,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	chunkedUploads.Lock()
	cleanupExpiredChunkedUploadsLocked(now)
	chunkedUploads.items[id] = sess
	chunkedUploads.Unlock()

	c.JSON(200, gin.H{
		"uploadId":    sess.ID,
		"chunkSize":   sess.ChunkSize,
		"totalChunks": sess.TotalChunks,
	})
}

// PUT /api/v1/uploads/:id/chunks/:index
func (s *server) putChunkedUploadPart(c *gin.Context) {
	noStore(c)
	id := strings.TrimSpace(c.Param("id"))
	index, err := strconv.Atoi(strings.TrimSpace(c.Param("index")))
	if err != nil || index < 0 {
		fail(c, 400, "分片序号无效")
		return
	}
	chunkedUploads.Lock()
	sess, ok := chunkedUploads.items[id]
	var dir string
	var totalChunks int
	var maxPart int64
	if ok && !sess.Completed {
		dir = sess.Dir
		totalChunks = sess.TotalChunks
		maxPart = sess.ChunkSize + 1024
		sess.UpdatedAt = time.Now()
	}
	chunkedUploads.Unlock()
	if !ok || dir == "" {
		fail(c, 404, "上传会话不存在或已完成")
		return
	}
	if index >= totalChunks {
		fail(c, 400, "分片序号超出范围")
		return
	}

	partPath := filepath.Join(dir, fmt.Sprintf("part_%06d", index))
	tmpPath := partPath + ".tmp"
	f, err := os.Create(tmpPath)
	if err != nil {
		internal(c, err)
		return
	}
	written, copyErr := io.Copy(f, io.LimitReader(c.Request.Body, maxPart+1))
	closeErr := f.Close()
	if copyErr != nil || closeErr != nil || written > maxPart {
		_ = os.Remove(tmpPath)
		fail(c, 400, "分片写入失败或超出单片大小")
		return
	}
	if err := os.Rename(tmpPath, partPath); err != nil {
		_ = os.Remove(tmpPath)
		internal(c, err)
		return
	}
	c.JSON(200, gin.H{"ok": true, "index": index, "size": written})
}

// POST /api/v1/uploads/:id/complete
func (s *server) completeChunkedUpload(c *gin.Context) {
	noStore(c)
	id := strings.TrimSpace(c.Param("id"))
	chunkedUploads.Lock()
	sess, ok := chunkedUploads.items[id]
	if !ok {
		chunkedUploads.Unlock()
		fail(c, 404, "上传会话不存在或已过期")
		return
	}
	if sess.Completed {
		resp := gin.H{"uploadId": sess.ID, "size": sess.AssembledSize, "sha256": sess.AssembledSHA, "filename": sess.Filename}
		chunkedUploads.Unlock()
		c.JSON(200, resp)
		return
	}
	dir := sess.Dir
	totalChunks := sess.TotalChunks
	expectedSize := sess.TotalSize
	expectedSHA := sess.ExpectedSHA
	chunkedUploads.Unlock()

	assembledPath := filepath.Join(dir, "assembled")
	out, err := os.Create(assembledPath)
	if err != nil {
		internal(c, err)
		return
	}
	hasher := sha256.New()
	mw := io.MultiWriter(out, hasher)
	var totalWritten int64
	for i := 0; i < totalChunks; i++ {
		partPath := filepath.Join(dir, fmt.Sprintf("part_%06d", i))
		pf, openErr := os.Open(partPath)
		if openErr != nil {
			_ = out.Close()
			_ = os.Remove(assembledPath)
			fail(c, 400, fmt.Sprintf("缺少分片 #%d，请重试上传", i))
			return
		}
		n, copyErr := io.Copy(mw, pf)
		_ = pf.Close()
		if copyErr != nil {
			_ = out.Close()
			_ = os.Remove(assembledPath)
			internal(c, copyErr)
			return
		}
		totalWritten += n
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(assembledPath)
		internal(c, err)
		return
	}
	actualSHA := hex.EncodeToString(hasher.Sum(nil))
	if totalWritten != expectedSize {
		_ = os.Remove(assembledPath)
		fail(c, 400, fmt.Sprintf("合并后文件大小不匹配（期望 %d，实际 %d）", expectedSize, totalWritten))
		return
	}
	if expectedSHA != "" && actualSHA != expectedSHA {
		_ = os.Remove(assembledPath)
		fail(c, 400, "合并后文件 SHA-256 校验不匹配")
		return
	}
	// Remove individual chunk files now that the assembled file is complete.
	for i := 0; i < totalChunks; i++ {
		_ = os.Remove(filepath.Join(dir, fmt.Sprintf("part_%06d", i)))
	}

	chunkedUploads.Lock()
	if cur, exists := chunkedUploads.items[id]; exists {
		cur.AssembledPath = assembledPath
		cur.AssembledSize = totalWritten
		cur.AssembledSHA = actualSHA
		cur.Completed = true
		cur.UpdatedAt = time.Now()
	}
	chunkedUploads.Unlock()

	c.JSON(200, gin.H{
		"uploadId": id,
		"size":     totalWritten,
		"sha256":   actualSHA,
		"filename": sess.Filename,
	})
}

// DELETE /api/v1/uploads/:id
func (s *server) abortChunkedUpload(c *gin.Context) {
	noStore(c)
	id := strings.TrimSpace(c.Param("id"))
	chunkedUploads.Lock()
	if sess, ok := chunkedUploads.items[id]; ok {
		_ = os.RemoveAll(sess.Dir)
		delete(chunkedUploads.items, id)
	}
	chunkedUploads.Unlock()
	c.Status(204)
}

// acquireChunkedUpload returns the assembled file path and filename for a completed chunked upload.
// When consume is true, the session is removed and the caller must call cleanup() when finished.
func acquireChunkedUpload(uploadID string, consume bool) (string, string, int64, func(), error) {
	id := strings.TrimSpace(uploadID)
	if id == "" {
		return "", "", 0, func() {}, errors.New("缺少 uploadId")
	}
	chunkedUploads.Lock()
	sess, ok := chunkedUploads.items[id]
	if !ok || !sess.Completed || sess.AssembledPath == "" {
		chunkedUploads.Unlock()
		return "", "", 0, func() {}, errors.New("分片上传会话不存在、未完成或已过期")
	}
	path := sess.AssembledPath
	name := sess.Filename
	size := sess.AssembledSize
	dir := sess.Dir
	if consume {
		delete(chunkedUploads.items, id)
	} else {
		sess.UpdatedAt = time.Now()
	}
	chunkedUploads.Unlock()
	cleanup := func() {}
	if consume {
		cleanup = func() { _ = os.RemoveAll(dir) }
	}
	return path, name, size, cleanup, nil
}
