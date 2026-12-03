package public

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPublicIntegrationDocs(t *testing.T) {
	mux := http.NewServeMux()
	RegisterIntegrationDocs(mux)
	request := func(method, path, etag string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, nil)
		if etag != "" {
			req.Header.Set("If-None-Match", etag)
		}
		mux.ServeHTTP(recorder, req)
		return recorder
	}

	index := request(http.MethodGet, integrationPath, "")
	if index.Code != http.StatusOK || index.Header().Get("Content-Type") != "application/json; charset=utf-8" {
		t.Fatalf("unexpected index response: %d %v", index.Code, index.Header())
	}
	var manifest struct {
		Version   string
		Status    string
		Documents []struct {
			ID   string
			Path string
		}
	}
	if err := json.Unmarshal(index.Body.Bytes(), &manifest); err != nil {
		t.Fatalf("invalid integration index: %v", err)
	}
	if manifest.Version != "v2" || manifest.Status != "published" || len(manifest.Documents) != 2 {
		t.Fatalf("unexpected integration manifest: %+v", manifest)
	}

	for _, doc := range manifest.Documents {
		t.Run(doc.ID, func(t *testing.T) {
			get := request(http.MethodGet, doc.Path, "")
			headers := get.Header()
			etag := headers.Get("ETag")
			if get.Code != http.StatusOK || headers.Get("Content-Type") != markdownType ||
				headers.Get("X-Content-Type-Options") != "nosniff" || etag == "" ||
				!strings.HasPrefix(get.Body.String(), "# OpenAuth ") {
				t.Fatalf("unexpected document response: %d %v", get.Code, headers)
			}
			head := request(http.MethodHead, doc.Path, "")
			if head.Code != http.StatusOK || head.Header().Get("ETag") != etag || head.Body.Len() != 0 {
				t.Fatalf("unexpected HEAD response: %d %v", head.Code, head.Header())
			}
			cached := request(http.MethodGet, doc.Path, etag)
			if cached.Code != http.StatusNotModified || cached.Body.Len() != 0 {
				t.Errorf("expected empty conditional response, got %d", cached.Code)
			}
		})
	}
	if got := request(http.MethodPost, protocolPath, "").Code; got != http.StatusMethodNotAllowed {
		t.Errorf("POST status = %d, want 405", got)
	}
	if got := request(http.MethodGet, integrationPath+"/config.toml", "").Code; got != http.StatusNotFound {
		t.Errorf("unpublished file status = %d, want 404", got)
	}
}
