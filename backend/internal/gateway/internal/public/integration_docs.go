package public

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"fmt"
	"net/http"
	"time"
)

const (
	integrationPath = "/v2/public/integration"
	protocolPath    = integrationPath + "/protocol.md"
	guidePath       = integrationPath + "/guide.md"
	markdownType    = "text/markdown; charset=utf-8"
)

const integrationIndex = `{
  "version": "v2",
  "status": "published",
  "documents": [
    {"id": "protocol", "title": "业务应用接入协议", "path": "` + protocolPath + `", "content_type": "` + markdownType + `"},
    {"id": "guide", "title": "业务应用接入指南", "path": "` + guidePath + `", "content_type": "` + markdownType + `"}
  ]
}
`

//go:embed integration/protocol.md
var protocolDoc []byte

//go:embed integration/guide.md
var guideDoc []byte

// RegisterIntegrationDocs publishes the allowlisted integration documents.
func RegisterIntegrationDocs(mux *http.ServeMux) {
	mux.HandleFunc("GET "+integrationPath, integrationDocument("application/json; charset=utf-8", []byte(integrationIndex)))
	mux.HandleFunc("GET "+protocolPath, integrationDocument(markdownType, protocolDoc))
	mux.HandleFunc("GET "+guidePath, integrationDocument(markdownType, guideDoc))
}

func integrationDocument(contentType string, content []byte) http.HandlerFunc {
	etag := fmt.Sprintf(`"%x"`, sha256.Sum256(content))
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Cache-Control", "public, max-age=300")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("ETag", etag)
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(content))
	}
}
