package api

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"strconv"
	"strings"

	"github.com/opsbay/opsbay/internal/files"
)

// ---- payloads ----

type fileWriteRequest struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

type fileMkdirRequest struct {
	Path string `json:"path"`
}

type fileRenameRequest struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type fileChmodRequest struct {
	Path string `json:"path"`
	Mode string `json:"mode"`
}

type fileCompressRequest struct {
	Paths  []string `json:"paths"`
	Dest   string   `json:"dest"`
	Format string   `json:"format"`
}

type fileExtractRequest struct {
	Path string `json:"path"`
	Dest string `json:"dest"`
}

// ---- handlers ----

// handleListFiles serves GET /api/v1/files?path=&hidden=1.
func (s *Server) handleListFiles(w http.ResponseWriter, r *http.Request) {
	includeHidden := queryBool(r, "hidden")
	listing, err := s.files.List(r.URL.Query().Get("path"), includeHidden)
	if err != nil {
		writeFileError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, listing)
}

// handleFileStat serves GET /api/v1/files/stat?path=.
func (s *Server) handleFileStat(w http.ResponseWriter, r *http.Request) {
	entry, err := s.files.Stat(r.URL.Query().Get("path"))
	if err != nil {
		writeFileError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entry": entry})
}

// handleFileContent serves GET /api/v1/files/content?path=.
func (s *Server) handleFileContent(w http.ResponseWriter, r *http.Request) {
	content, err := s.files.Read(r.URL.Query().Get("path"))
	if err != nil {
		writeFileError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, content)
}

// handleWriteFile serves PUT /api/v1/files/content.
func (s *Server) handleWriteFile(w http.ResponseWriter, r *http.Request) {
	var req fileWriteRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "malformed JSON body")
		return
	}
	entry, created, err := s.files.Write(req.Path, req.Content)
	if err != nil {
		writeFileError(w, err)
		return
	}
	u := userFrom(r.Context())
	s.svc.RecordAudit(r.Context(), u.Username, "file.write", entry.Path, clientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"entry": entry, "created": created})
}

// handleFileMkdir serves POST /api/v1/files/mkdir.
func (s *Server) handleFileMkdir(w http.ResponseWriter, r *http.Request) {
	var req fileMkdirRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "malformed JSON body")
		return
	}
	entry, err := s.files.Mkdir(req.Path)
	if err != nil {
		writeFileError(w, err)
		return
	}
	u := userFrom(r.Context())
	s.svc.RecordAudit(r.Context(), u.Username, "file.mkdir", entry.Path, clientIP(r))
	writeJSON(w, http.StatusCreated, map[string]any{"entry": entry})
}

// handleFileRename serves POST /api/v1/files/rename.
func (s *Server) handleFileRename(w http.ResponseWriter, r *http.Request) {
	var req fileRenameRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "malformed JSON body")
		return
	}
	entry, err := s.files.Rename(req.From, req.To)
	if err != nil {
		writeFileError(w, err)
		return
	}
	u := userFrom(r.Context())
	s.svc.RecordAudit(r.Context(), u.Username, "file.rename", req.From+" -> "+entry.Path, clientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"entry": entry})
}

// handleFileChmod serves POST /api/v1/files/chmod.
func (s *Server) handleFileChmod(w http.ResponseWriter, r *http.Request) {
	var req fileChmodRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "malformed JSON body")
		return
	}
	entry, err := s.files.Chmod(req.Path, req.Mode)
	if err != nil {
		writeFileError(w, err)
		return
	}
	u := userFrom(r.Context())
	s.svc.RecordAudit(r.Context(), u.Username, "file.chmod", entry.Path+" "+entry.Mode, clientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"entry": entry})
}

// handleDeleteFile serves DELETE /api/v1/files?path=&recursive=1.
func (s *Server) handleDeleteFile(w http.ResponseWriter, r *http.Request) {
	rel := r.URL.Query().Get("path")
	recursive := queryBool(r, "recursive")
	if err := s.files.Delete(rel, recursive); err != nil {
		writeFileError(w, err)
		return
	}
	u := userFrom(r.Context())
	s.svc.RecordAudit(r.Context(), u.Username, "file.delete", rel, clientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleFileUpload serves POST /api/v1/files/upload?path=<dir> (multipart).
func (s *Server) handleFileUpload(w http.ResponseWriter, r *http.Request) {
	dir := r.URL.Query().Get("path")
	// Allow a little overhead on top of the per-file cap for multipart framing.
	maxBody := s.files.MaxUploadBytes()*4 + (1 << 20)
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeError(w, http.StatusRequestEntityTooLarge, "too_large", "upload exceeds the request size limit")
			return
		}
		writeError(w, http.StatusBadRequest, "invalid_body", "expected a multipart/form-data upload")
		return
	}
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()

	headers := r.MultipartForm.File["file"]
	if len(headers) == 0 {
		// Fall back to the first file field under any name.
		for _, fhs := range r.MultipartForm.File {
			headers = append(headers, fhs...)
		}
	}
	if len(headers) == 0 {
		writeError(w, http.StatusBadRequest, "invalid_input", "no files were uploaded (form field 'file')")
		return
	}

	uploads := make([]files.UploadFile, 0, len(headers))
	closers := make([]io.Closer, 0, len(headers))
	defer func() {
		for _, c := range closers {
			_ = c.Close()
		}
	}()
	for _, fh := range headers {
		f, err := fh.Open()
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_body", "could not read uploaded file")
			return
		}
		closers = append(closers, f)
		uploads = append(uploads, files.UploadFile{Name: fh.Filename, Reader: f})
	}

	entries, err := s.files.Upload(dir, uploads)
	if err != nil {
		writeFileError(w, err)
		return
	}
	u := userFrom(r.Context())
	for _, e := range entries {
		s.svc.RecordAudit(r.Context(), u.Username, "file.upload", e.Path, clientIP(r))
	}
	writeJSON(w, http.StatusCreated, map[string]any{"uploaded": entries, "total": len(entries)})
}

// handleFileDownload serves GET /api/v1/files/download?path=.
func (s *Server) handleFileDownload(w http.ResponseWriter, r *http.Request) {
	f, entry, err := s.files.OpenDownload(r.URL.Query().Get("path"))
	if err != nil {
		writeFileError(w, err)
		return
	}
	defer func() { _ = f.Close() }()

	u := userFrom(r.Context())
	s.svc.RecordAudit(r.Context(), u.Username, "file.download", entry.Path, clientIP(r))

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", path.Base(entry.Name)))
	w.Header().Set("Content-Length", strconv.FormatInt(entry.Size, 10))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, f)
}

// handleFileCompress serves POST /api/v1/files/compress.
func (s *Server) handleFileCompress(w http.ResponseWriter, r *http.Request) {
	var req fileCompressRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "malformed JSON body")
		return
	}
	entry, err := s.files.Compress(req.Paths, req.Dest, req.Format)
	if err != nil {
		writeFileError(w, err)
		return
	}
	u := userFrom(r.Context())
	s.svc.RecordAudit(r.Context(), u.Username, "file.compress", entry.Path, clientIP(r))
	writeJSON(w, http.StatusCreated, map[string]any{"entry": entry})
}

// handleFileExtract serves POST /api/v1/files/extract.
func (s *Server) handleFileExtract(w http.ResponseWriter, r *http.Request) {
	var req fileExtractRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "malformed JSON body")
		return
	}
	count, dest, err := s.files.Extract(req.Path, req.Dest)
	if err != nil {
		writeFileError(w, err)
		return
	}
	u := userFrom(r.Context())
	s.svc.RecordAudit(r.Context(), u.Username, "file.extract", req.Path, clientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"extracted": count, "dest": dest})
}

// handleFileUsage serves GET /api/v1/files/usage?path=.
func (s *Server) handleFileUsage(w http.ResponseWriter, r *http.Request) {
	usage, err := s.files.Usage(r.URL.Query().Get("path"))
	if err != nil {
		writeFileError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, usage)
}

// ---- helpers ----

// requireFiles answers 503 when the file manager could not be initialised
// (for example when the configured root directory is not creatable).
func (s *Server) requireFiles(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.files == nil {
			writeError(w, http.StatusServiceUnavailable, "files_unavailable",
				"the file manager is not available on this host")
			return
		}
		next(w, r)
	}
}

// writeFileError maps files package errors onto HTTP responses.
func writeFileError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, files.ErrInvalidPath):
		writeError(w, http.StatusBadRequest, "invalid_path", err.Error())
	case errors.Is(err, files.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "file or directory not found")
	case errors.Is(err, files.ErrDirNotEmpty):
		writeError(w, http.StatusConflict, "directory_not_empty", "directory is not empty; pass recursive=1 to delete it")
	case errors.Is(err, files.ErrConflict):
		writeError(w, http.StatusConflict, "conflict", err.Error())
	case errors.Is(err, files.ErrTooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", err.Error())
	case errors.Is(err, files.ErrUnsupportedArchive):
		writeError(w, http.StatusBadRequest, "unsupported_archive", err.Error())
	case errors.Is(err, files.ErrInvalidArchive):
		writeError(w, http.StatusUnprocessableEntity, "invalid_archive", err.Error())
	case errors.Is(err, files.ErrNotRegularFile):
		writeError(w, http.StatusBadRequest, "invalid_path", err.Error())
	default:
		writeError(w, http.StatusInternalServerError, "internal_error", "unexpected server error")
	}
}

// queryBool parses a truthy query parameter ("1", "true", "yes", "on").
func queryBool(r *http.Request, key string) bool {
	switch strings.ToLower(strings.TrimSpace(r.URL.Query().Get(key))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}
