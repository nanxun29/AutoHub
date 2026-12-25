package main

import (
	"encoding/base64"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

type aiMediaEntry struct {
	data      []byte
	mime      string
	createdAt time.Time
}

const (
	aiMediaMaxEntries = 64
	aiMediaTTL        = 24 * time.Hour
)

var (
	aiMediaMu    sync.Mutex
	aiMediaOrder []string
	aiMediaStore = map[string]aiMediaEntry{}
)

func storeAIMedia(rawBase64 string) string {
	cleaned := strings.TrimSpace(rawBase64)
	if cleaned == "" {
		return ""
	}
	mime := "image/jpeg"
	if strings.HasPrefix(cleaned, "data:") {
		if comma := strings.Index(cleaned, ","); comma > 0 {
			header := cleaned[:comma]
			cleaned = cleaned[comma+1:]
			if semi := strings.Index(header, ";"); semi > 5 {
				mime = header[5:semi]
			}
		}
	} else if strings.HasPrefix(cleaned, "iVBORw0KGgo") {
		mime = "image/png"
	} else if strings.HasPrefix(cleaned, "UklGR") {
		mime = "image/webp"
	} else if strings.HasPrefix(cleaned, "R0lGOD") {
		mime = "image/gif"
	}
	switch mime {
	case "image/png", "image/jpeg", "image/jpg", "image/webp", "image/gif":
	default:
		mime = "image/jpeg"
	}
	data, err := base64.StdEncoding.DecodeString(cleaned)
	if err != nil || len(data) == 0 {
		return ""
	}

	id := randomID()
	now := time.Now()

	aiMediaMu.Lock()
	defer aiMediaMu.Unlock()
	// Evict expired or overflow entries
	kept := aiMediaOrder[:0]
	for _, oldID := range aiMediaOrder {
		if ent, ok := aiMediaStore[oldID]; ok && now.Sub(ent.createdAt) < aiMediaTTL {
			kept = append(kept, oldID)
		} else {
			delete(aiMediaStore, oldID)
		}
	}
	aiMediaOrder = kept
	for len(aiMediaOrder) >= aiMediaMaxEntries {
		oldest := aiMediaOrder[0]
		aiMediaOrder = aiMediaOrder[1:]
		delete(aiMediaStore, oldest)
	}
	aiMediaStore[id] = aiMediaEntry{data: data, mime: mime, createdAt: now}
	aiMediaOrder = append(aiMediaOrder, id)
	return "/api/v1/ai/media/" + id
}

func (s *server) getAIMedia(c *gin.Context) {
	id := strings.TrimSpace(c.Param("id"))
	aiMediaMu.Lock()
	ent, ok := aiMediaStore[id]
	if ok && time.Since(ent.createdAt) >= aiMediaTTL {
		delete(aiMediaStore, id)
		ok = false
	}
	aiMediaMu.Unlock()
	if !ok {
		fail(c, 404, "图片已过期或不存在")
		return
	}
	c.Header("Cache-Control", "private, max-age=3600")
	c.Data(200, ent.mime, ent.data)
}
