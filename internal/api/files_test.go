package api

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/opsbay/opsbay/internal/files"
)

// fileList decodes a GET /api/v1/files response.
func fileList(t *testing.T, rec *httptest.ResponseRecorder) files.Listing {
	t.Helper()
	var out files.Listing
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode listing %q: %v", rec.Body.String(), err)
	}
	return out
}

func fileEntry(t *testing.T, rec *httptest.ResponseRecorder) files.Entry {
	t.Helper()
	var out struct {
		Entry files.Entry `json:"entry"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode entry %q: %v", rec.Body.String(), err)
	}
	return out.Entry
}

// writeTestFile creates a file through the API and returns its entry.
func (e *testEnv) writeTestFile(t *testing.T, path, content string) files.Entry {
	t.Helper()
	rec := e.do(t, http.MethodPut, "/api/v1/files/content", e.admin, map[string]any{
		"path":    path,
		"content": content,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("write %s: %d %s", path, rec.Code, rec.Body.String())
	}
	return fileEntry(t, rec)
}

func TestFileListRootStartsEmpty(t *testing.T) {
	env := newTestEnv(t)
	rec := env.do(t, http.MethodGet, "/api/v1/files", env.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	listing := fileList(t, rec)
	if listing.Path != "" || listing.Parent != "" || listing.Total != 0 {
		t.Errorf("unexpected empty listing: %+v", listing)
	}
	if listing.Root == "" {
		t.Error("root should be reported")
	}
}

func TestFileListRequiresAuth(t *testing.T) {
	env := newTestEnv(t)
	rec := env.do(t, http.MethodGet, "/api/v1/files", "", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func TestFileWriteReadAndListFlow(t *testing.T) {
	env := newTestEnv(t)
	entry := env.writeTestFile(t, "docs/hello.txt", "hello opsbay")
	if entry.Path != "docs/hello.txt" || entry.Size != 12 || entry.Mode != "0644" {
		t.Errorf("unexpected entry: %+v", entry)
	}

	rec := env.do(t, http.MethodGet, "/api/v1/files/content?path="+url.QueryEscape("docs/hello.txt"), env.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("read: %d %s", rec.Code, rec.Body.String())
	}
	var content files.Content
	if err := json.Unmarshal(rec.Body.Bytes(), &content); err != nil {
		t.Fatal(err)
	}
	if content.Content != "hello opsbay" || content.Binary || content.Truncated {
		t.Errorf("unexpected content: %+v", content)
	}

	rec = env.do(t, http.MethodGet, "/api/v1/files?path=docs", env.admin, nil)
	listing := fileList(t, rec)
	if listing.Total != 1 || listing.Entries[0].Name != "hello.txt" {
		t.Errorf("unexpected listing: %+v", listing)
	}
	if listing.Parent != "" {
		t.Errorf("docs parent = %q, want root", listing.Parent)
	}
}

func TestFileWriteReportsCreatedFlag(t *testing.T) {
	env := newTestEnv(t)
	rec := env.do(t, http.MethodPut, "/api/v1/files/content", env.admin, map[string]any{
		"path": "new.txt", "content": "v1",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if m := decodeMap(t, rec); m["created"] != true {
		t.Errorf("created = %v, want true", m["created"])
	}
	rec = env.do(t, http.MethodPut, "/api/v1/files/content", env.admin, map[string]any{
		"path": "new.txt", "content": "v2",
	})
	if m := decodeMap(t, rec); m["created"] != false {
		t.Errorf("created = %v, want false on overwrite", m["created"])
	}
}

func TestFileMkdirRenameChmodDelete(t *testing.T) {
	env := newTestEnv(t)
	rec := env.do(t, http.MethodPost, "/api/v1/files/mkdir", env.admin, map[string]any{"path": "projects"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("mkdir: %d %s", rec.Code, rec.Body.String())
	}
	if e := fileEntry(t, rec); !e.IsDir || e.Path != "projects" {
		t.Errorf("unexpected entry: %+v", e)
	}
	// Duplicate mkdir conflicts.
	if rec = env.do(t, http.MethodPost, "/api/v1/files/mkdir", env.admin, map[string]any{"path": "projects"}); rec.Code != http.StatusConflict {
		t.Errorf("duplicate mkdir status = %d, want 409", rec.Code)
	}

	env.writeTestFile(t, "projects/app.txt", "x")
	rec = env.do(t, http.MethodPost, "/api/v1/files/rename", env.admin, map[string]any{
		"from": "projects/app.txt", "to": "projects/main.txt",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("rename: %d %s", rec.Code, rec.Body.String())
	}
	if e := fileEntry(t, rec); e.Path != "projects/main.txt" {
		t.Errorf("renamed path = %q", e.Path)
	}

	rec = env.do(t, http.MethodPost, "/api/v1/files/chmod", env.admin, map[string]any{
		"path": "projects/main.txt", "mode": "0755",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("chmod: %d %s", rec.Code, rec.Body.String())
	}
	if e := fileEntry(t, rec); e.Mode != "0755" {
		t.Errorf("mode = %q, want 0755", e.Mode)
	}

	// Non-empty directory needs recursive=1.
	rec = env.do(t, http.MethodDelete, "/api/v1/files?path=projects", env.admin, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("delete non-empty: %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "directory_not_empty") {
		t.Errorf("error code missing: %s", rec.Body.String())
	}
	rec = env.do(t, http.MethodDelete, "/api/v1/files?path=projects&recursive=1", env.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("recursive delete: %d %s", rec.Code, rec.Body.String())
	}
	if rec = env.do(t, http.MethodGet, "/api/v1/files/stat?path=projects", env.admin, nil); rec.Code != http.StatusNotFound {
		t.Errorf("stat after delete = %d, want 404", rec.Code)
	}
}

func TestFileTraversalRejectedByAPI(t *testing.T) {
	env := newTestEnv(t)
	paths := []string{
		"/api/v1/files?path=" + url.QueryEscape("../etc"),
		"/api/v1/files/content?path=" + url.QueryEscape("../../etc/passwd"),
		"/api/v1/files/stat?path=" + url.QueryEscape("a/../../b"),
	}
	for _, p := range paths {
		rec := env.do(t, http.MethodGet, p, env.admin, nil)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("GET %s = %d, want 400 (%s)", p, rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), "invalid_path") {
			t.Errorf("GET %s missing invalid_path code: %s", p, rec.Body.String())
		}
	}
	rec := env.do(t, http.MethodPut, "/api/v1/files/content", env.admin, map[string]any{
		"path": "../escape.txt", "content": "nope",
	})
	if rec.Code != http.StatusBadRequest {
		t.Errorf("write traversal = %d, want 400", rec.Code)
	}
}

func TestFileUploadAndDownload(t *testing.T) {
	env := newTestEnv(t)

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("file", "notes.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write([]byte("uploaded payload")); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/files/upload?path=", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+env.admin)
	rec := httptest.NewRecorder()
	env.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body.String())
	}
	var up struct {
		Uploaded []files.Entry `json:"uploaded"`
		Total    int           `json:"total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &up); err != nil {
		t.Fatal(err)
	}
	if up.Total != 1 || up.Uploaded[0].Name != "notes.txt" || up.Uploaded[0].Size != 16 {
		t.Errorf("unexpected upload result: %+v", up)
	}

	rec = env.do(t, http.MethodGet, "/api/v1/files/download?path=notes.txt", env.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("download: %d %s", rec.Code, rec.Body.String())
	}
	if rec.Body.String() != "uploaded payload" {
		t.Errorf("downloaded body = %q", rec.Body.String())
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, "notes.txt") {
		t.Errorf("Content-Disposition = %q", cd)
	}
}

func TestFileCompressExtractAPI(t *testing.T) {
	env := newTestEnv(t)
	env.writeTestFile(t, "site/index.html", "<h1>hi</h1>")
	env.writeTestFile(t, "site/about.html", "<h1>about</h1>")

	rec := env.do(t, http.MethodPost, "/api/v1/files/compress", env.admin, map[string]any{
		"paths": []string{"site"}, "dest": "backup/site.tar.gz", "format": "tar.gz",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("compress: %d %s", rec.Code, rec.Body.String())
	}
	if e := fileEntry(t, rec); e.Path != "backup/site.tar.gz" || e.Size == 0 {
		t.Errorf("unexpected archive entry: %+v", e)
	}

	rec = env.do(t, http.MethodPost, "/api/v1/files/extract", env.admin, map[string]any{
		"path": "backup/site.tar.gz", "dest": "restored",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("extract: %d %s", rec.Code, rec.Body.String())
	}
	m := decodeMap(t, rec)
	if m["extracted"] != float64(2) || m["dest"] != "restored" {
		t.Errorf("unexpected extract result: %v", m)
	}
	rec = env.do(t, http.MethodGet, "/api/v1/files/content?path="+url.QueryEscape("restored/site/about.html"), env.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("extracted file unreadable: %d %s", rec.Code, rec.Body.String())
	}

	// Unsupported archive formats answer 400.
	rec = env.do(t, http.MethodPost, "/api/v1/files/compress", env.admin, map[string]any{
		"paths": []string{"site"}, "dest": "x.rar", "format": "rar",
	})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "unsupported_archive") {
		t.Errorf("unsupported format: %d %s", rec.Code, rec.Body.String())
	}
}

func TestFileUsageEndpoint(t *testing.T) {
	env := newTestEnv(t)
	env.writeTestFile(t, "a.txt", "12345")
	rec := env.do(t, http.MethodGet, "/api/v1/files/usage?path=", env.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("usage: %d %s", rec.Code, rec.Body.String())
	}
	var usage files.Usage
	if err := json.Unmarshal(rec.Body.Bytes(), &usage); err != nil {
		t.Fatal(err)
	}
	if usage.Files != 1 || usage.Bytes != 5 {
		t.Errorf("unexpected usage: %+v", usage)
	}
}

func TestFileViewerIsReadOnly(t *testing.T) {
	env := newTestEnv(t)
	env.writeTestFile(t, "readme.txt", "hello")

	// Create a viewer account through the admin API.
	rec := env.do(t, http.MethodPost, "/api/v1/users", env.admin, map[string]any{
		"username": "viewer1", "email": "viewer1@example.com", "password": "viewerpass1", "role": "viewer",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create viewer: %d %s", rec.Code, rec.Body.String())
	}
	viewer := env.login(t, "viewer1", "viewerpass1")

	if rec = env.do(t, http.MethodGet, "/api/v1/files", viewer, nil); rec.Code != http.StatusOK {
		t.Errorf("viewer list = %d, want 200", rec.Code)
	}
	if rec = env.do(t, http.MethodGet, "/api/v1/files/content?path=readme.txt", viewer, nil); rec.Code != http.StatusOK {
		t.Errorf("viewer read = %d, want 200", rec.Code)
	}
	if rec = env.do(t, http.MethodPut, "/api/v1/files/content", viewer, map[string]any{
		"path": "readme.txt", "content": "hacked",
	}); rec.Code != http.StatusForbidden {
		t.Errorf("viewer write = %d, want 403", rec.Code)
	}
	if rec = env.do(t, http.MethodPost, "/api/v1/files/mkdir", viewer, map[string]any{"path": "nope"}); rec.Code != http.StatusForbidden {
		t.Errorf("viewer mkdir = %d, want 403", rec.Code)
	}
	if rec = env.do(t, http.MethodDelete, "/api/v1/files?path=readme.txt", viewer, nil); rec.Code != http.StatusForbidden {
		t.Errorf("viewer delete = %d, want 403", rec.Code)
	}
}

func TestFileMutationsAreAudited(t *testing.T) {
	env := newTestEnv(t)
	env.writeTestFile(t, "audited.txt", "x")
	rec := env.do(t, http.MethodPost, "/api/v1/files/mkdir", env.admin, map[string]any{"path": "audited-dir"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("mkdir: %d %s", rec.Code, rec.Body.String())
	}
	rec = env.do(t, http.MethodGet, "/api/v1/audit?limit=50", env.admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("audit: %d %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, action := range []string{"file.write", "file.mkdir"} {
		if !strings.Contains(body, action) {
			t.Errorf("audit log missing %q: %s", action, body)
		}
	}
}

func TestFileEndpointsRejectMalformedBody(t *testing.T) {
	env := newTestEnv(t)
	rec := env.do(t, http.MethodPost, "/api/v1/files/mkdir", env.admin, map[string]any{"path": "x", "bogus": 1})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown field: %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "invalid_body") {
		t.Errorf("expected invalid_body, got %s", rec.Body.String())
	}
}
