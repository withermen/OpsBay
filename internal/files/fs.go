// Package files implements OpsBay's root-jailed file manager: a safe directory
// browser with text editing, uploads/downloads, permission changes, archive
// creation and extraction.
//
// Every path handed to this package is client-supplied, so all of them pass
// through resolve(), which rejects traversal segments, NUL bytes, absolute
// paths and symlinks that escape the configured root.
package files

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Sentinel errors mapped onto HTTP responses by the API layer.
var (
	// ErrInvalidPath marks a rejected path (traversal, absolute, symlink escape).
	ErrInvalidPath = errors.New("invalid path")
	// ErrNotFound marks a missing file or directory.
	ErrNotFound = errors.New("not found")
	// ErrConflict marks an operation that collides with an existing entry.
	ErrConflict = errors.New("already exists")
	// ErrDirNotEmpty marks a non-recursive delete of a non-empty directory.
	ErrDirNotEmpty = errors.New("directory not empty")
	// ErrTooLarge marks a payload that exceeds the configured size cap.
	ErrTooLarge = errors.New("payload too large")
	// ErrUnsupportedArchive marks an archive format OpsBay cannot handle.
	ErrUnsupportedArchive = errors.New("unsupported archive format")
	// ErrInvalidArchive marks a corrupt or hostile archive.
	ErrInvalidArchive = errors.New("invalid archive")
	// ErrNotRegularFile marks an operation that requires a plain file.
	ErrNotRegularFile = errors.New("not a regular file")
)

// Default size caps. They keep a misbehaving client from exhausting memory.
const (
	DefaultMaxReadBytes    = 1 << 20  // 1 MiB shown in the editor
	DefaultMaxWriteBytes   = 2 << 20  // 2 MiB per editor save
	DefaultMaxUploadBytes  = 64 << 20 // 64 MiB per uploaded file
	DefaultMaxExtractBytes = 256 << 20
	DefaultMaxExtractFiles = 4096
)

// Options configures a Manager.
type Options struct {
	// Root is the directory the file manager is jailed to.
	Root string
	// MaxReadBytes caps how much of a text file is returned to the editor.
	MaxReadBytes int64
	// MaxWriteBytes caps the size of a single editor save.
	MaxWriteBytes int64
	// MaxUploadBytes caps the size of a single uploaded file.
	MaxUploadBytes int64
	// MaxExtractBytes caps the total uncompressed size of an extraction.
	MaxExtractBytes int64
	// MaxExtractFiles caps how many entries an extraction may create.
	MaxExtractFiles int
}

// Manager performs filesystem operations confined to a single root directory.
type Manager struct {
	root            string
	maxRead         int64
	maxWrite        int64
	maxUpload       int64
	maxExtract      int64
	maxExtractFiles int
}

// New builds a Manager. The root directory is created when it does not exist so
// the panel works out of the box on a fresh host.
func New(opts Options) (*Manager, error) {
	root := strings.TrimSpace(opts.Root)
	if root == "" {
		return nil, fmt.Errorf("%w: files root must not be empty", ErrInvalidPath)
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidPath, err)
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return nil, fmt.Errorf("create files root %q: %w", abs, err)
	}
	// Resolve symlinks once so containment checks compare like with like.
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, fmt.Errorf("resolve files root %q: %w", abs, err)
	}
	m := &Manager{
		root:            filepath.Clean(real),
		maxRead:         opts.MaxReadBytes,
		maxWrite:        opts.MaxWriteBytes,
		maxUpload:       opts.MaxUploadBytes,
		maxExtract:      opts.MaxExtractBytes,
		maxExtractFiles: opts.MaxExtractFiles,
	}
	if m.maxRead <= 0 {
		m.maxRead = DefaultMaxReadBytes
	}
	if m.maxWrite <= 0 {
		m.maxWrite = DefaultMaxWriteBytes
	}
	if m.maxUpload <= 0 {
		m.maxUpload = DefaultMaxUploadBytes
	}
	if m.maxExtract <= 0 {
		m.maxExtract = DefaultMaxExtractBytes
	}
	if m.maxExtractFiles <= 0 {
		m.maxExtractFiles = DefaultMaxExtractFiles
	}
	return m, nil
}

// Root returns the absolute root directory the manager is jailed to.
func (m *Manager) Root() string { return m.root }

// MaxUploadBytes returns the per-file upload cap (used to size request bodies).
func (m *Manager) MaxUploadBytes() int64 { return m.maxUpload }

// Entry describes a single directory entry.
type Entry struct {
	Name      string    `json:"name"`
	Path      string    `json:"path"`
	IsDir     bool      `json:"is_dir"`
	IsSymlink bool      `json:"is_symlink"`
	Size      int64     `json:"size"`
	Mode      string    `json:"mode"`
	ModTime   time.Time `json:"mod_time"`
	Ext       string    `json:"ext"`
}

// Listing is the result of List.
type Listing struct {
	Path    string  `json:"path"`
	Root    string  `json:"root"`
	Parent  string  `json:"parent"`
	Entries []Entry `json:"entries"`
	Total   int     `json:"total"`
}

// Content is the result of Read.
type Content struct {
	Path      string    `json:"path"`
	Content   string    `json:"content"`
	Size      int64     `json:"size"`
	Truncated bool      `json:"truncated"`
	Binary    bool      `json:"binary"`
	Mode      string    `json:"mode"`
	ModTime   time.Time `json:"mod_time"`
}

// Usage summarises the disk footprint of a directory tree.
type Usage struct {
	Path  string `json:"path"`
	Files int    `json:"files"`
	Dirs  int    `json:"dirs"`
	Bytes int64  `json:"bytes"`
}

// ---- path handling ----

// CleanRel normalises a client-supplied relative path. It returns "" for the
// root itself and rejects traversal, NUL bytes and over-long paths.
func CleanRel(rel string) (string, error) {
	if strings.ContainsRune(rel, 0) {
		return "", fmt.Errorf("%w: path must not contain a NUL byte", ErrInvalidPath)
	}
	s := strings.TrimSpace(rel)
	s = strings.ReplaceAll(s, "\\", "/")
	s = strings.TrimLeft(s, "/")
	if s == "" || s == "." {
		return "", nil
	}
	if len(s) > 4096 {
		return "", fmt.Errorf("%w: path is too long", ErrInvalidPath)
	}
	for _, seg := range strings.Split(s, "/") {
		if seg == ".." {
			return "", fmt.Errorf("%w: path must not contain '..'", ErrInvalidPath)
		}
	}
	c := strings.TrimPrefix(path.Clean("/"+s), "/")
	if c == "" || c == "." {
		return "", nil
	}
	return c, nil
}

// within reports whether abs is the root or lives underneath it.
func (m *Manager) within(abs string) bool {
	if abs == m.root {
		return true
	}
	return strings.HasPrefix(abs, m.root+string(os.PathSeparator))
}

// resolve turns a relative path into a safe absolute path plus its clean
// relative form. Symlinks are followed and the result must stay inside root.
func (m *Manager) resolve(rel string) (abs, clean string, err error) {
	clean, err = CleanRel(rel)
	if err != nil {
		return "", "", err
	}
	abs = m.root
	if clean != "" {
		abs = filepath.Join(m.root, filepath.FromSlash(clean))
	}
	if !m.within(abs) {
		return "", "", fmt.Errorf("%w: path escapes the file manager root", ErrInvalidPath)
	}
	real, err := m.resolveExisting(abs)
	if err != nil {
		return "", "", err
	}
	if !m.within(real) {
		return "", "", fmt.Errorf("%w: path escapes the file manager root via a symlink", ErrInvalidPath)
	}
	return abs, clean, nil
}

// resolveExisting resolves symlinks for the deepest existing ancestor of abs
// and re-appends the not-yet-existing suffix.
func (m *Manager) resolveExisting(abs string) (string, error) {
	cur := abs
	var suffix []string
	for {
		_, err := os.Lstat(cur)
		if err == nil {
			real, evalErr := filepath.EvalSymlinks(cur)
			if evalErr != nil {
				return "", fmt.Errorf("%w: cannot resolve path (%v)", ErrInvalidPath, evalErr)
			}
			for i := len(suffix) - 1; i >= 0; i-- {
				real = filepath.Join(real, suffix[i])
			}
			return real, nil
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return abs, nil
		}
		suffix = append(suffix, filepath.Base(cur))
		cur = parent
	}
}

// parentOf returns the relative parent path ("" at the root).
func parentOf(clean string) string {
	if clean == "" {
		return ""
	}
	if i := strings.LastIndex(clean, "/"); i >= 0 {
		return clean[:i]
	}
	return ""
}

// entryFor builds an Entry for an absolute path with its relative path.
func entryFor(abs, clean string) (Entry, error) {
	info, err := os.Lstat(abs)
	if err != nil {
		if os.IsNotExist(err) {
			return Entry{}, ErrNotFound
		}
		return Entry{}, err
	}
	e := Entry{
		Name:      filepath.Base(abs),
		Path:      clean,
		IsDir:     info.IsDir(),
		IsSymlink: info.Mode()&os.ModeSymlink != 0,
		Size:      info.Size(),
		Mode:      fmt.Sprintf("%04o", info.Mode().Perm()),
		ModTime:   info.ModTime().UTC(),
	}
	if e.IsDir {
		e.Size = 0
		e.Ext = ""
	} else {
		e.Ext = strings.ToLower(strings.TrimPrefix(filepath.Ext(e.Name), "."))
	}
	return e, nil
}

// ---- read operations ----

// List returns the entries of a directory. Hidden entries (leading dot) are
// omitted unless includeHidden is set.
func (m *Manager) List(rel string, includeHidden bool) (*Listing, error) {
	abs, clean, err := m.resolve(rel)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%w: %q is not a directory", ErrInvalidPath, clean)
	}
	dirEntries, err := os.ReadDir(abs)
	if err != nil {
		return nil, err
	}
	entries := make([]Entry, 0, len(dirEntries))
	for _, de := range dirEntries {
		name := de.Name()
		if !includeHidden && strings.HasPrefix(name, ".") {
			continue
		}
		info, infoErr := de.Info()
		if infoErr != nil {
			continue // entry vanished between ReadDir and Info
		}
		child := name
		if clean != "" {
			child = clean + "/" + name
		}
		e := Entry{
			Name:      name,
			Path:      child,
			IsDir:     de.IsDir(),
			IsSymlink: de.Type()&os.ModeSymlink != 0,
			Size:      info.Size(),
			Mode:      fmt.Sprintf("%04o", info.Mode().Perm()),
			ModTime:   info.ModTime().UTC(),
		}
		if e.IsDir {
			e.Size = 0
		} else {
			e.Ext = strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
		}
		entries = append(entries, e)
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})
	return &Listing{
		Path:    clean,
		Root:    m.root,
		Parent:  parentOf(clean),
		Entries: entries,
		Total:   len(entries),
	}, nil
}

// Stat describes a single path.
func (m *Manager) Stat(rel string) (Entry, error) {
	abs, clean, err := m.resolve(rel)
	if err != nil {
		return Entry{}, err
	}
	if clean == "" {
		info, statErr := os.Stat(abs)
		if statErr != nil {
			return Entry{}, statErr
		}
		return Entry{
			Name:    ".",
			Path:    "",
			IsDir:   true,
			Mode:    fmt.Sprintf("%04o", info.Mode().Perm()),
			ModTime: info.ModTime().UTC(),
		}, nil
	}
	return entryFor(abs, clean)
}

// Read returns the text content of a file, capped at MaxReadBytes. Binary files
// are flagged and returned without content.
func (m *Manager) Read(rel string) (*Content, error) {
	abs, clean, err := m.resolve(rel)
	if err != nil {
		return nil, err
	}
	if clean == "" {
		return nil, fmt.Errorf("%w: cannot read the root directory", ErrInvalidPath)
	}
	info, err := os.Stat(abs)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if info.IsDir() {
		return nil, fmt.Errorf("%w: %q is a directory", ErrInvalidPath, clean)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: %q", ErrNotRegularFile, clean)
	}
	f, err := os.Open(abs)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	buf, err := io.ReadAll(io.LimitReader(f, m.maxRead+1))
	if err != nil {
		return nil, err
	}
	out := &Content{
		Path:    clean,
		Size:    info.Size(),
		Mode:    fmt.Sprintf("%04o", info.Mode().Perm()),
		ModTime: info.ModTime().UTC(),
	}
	if isBinary(buf) {
		out.Binary = true
		return out, nil
	}
	if int64(len(buf)) > m.maxRead {
		out.Truncated = true
		buf = buf[:m.maxRead]
	}
	out.Content = string(buf)
	return out, nil
}

// isBinary sniffs for a NUL byte in the first 512 bytes.
func isBinary(buf []byte) bool {
	limit := len(buf)
	if limit > 512 {
		limit = 512
	}
	for i := 0; i < limit; i++ {
		if buf[i] == 0 {
			return true
		}
	}
	return false
}

// Usage walks a directory tree and totals its footprint.
func (m *Manager) Usage(rel string) (*Usage, error) {
	abs, clean, err := m.resolve(rel)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%w: %q is not a directory", ErrInvalidPath, clean)
	}
	out := &Usage{Path: clean}
	err = filepath.WalkDir(abs, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil // skip unreadable entries instead of failing the walk
		}
		if p == abs {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil // never follow symlinks out of the jail
		}
		if d.IsDir() {
			out.Dirs++
			return nil
		}
		info, infoErr := d.Info()
		if infoErr != nil {
			return nil
		}
		out.Files++
		out.Bytes += info.Size()
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ---- write operations ----

// Write stores text content at rel, creating parent directories as needed. It
// reports whether the file was newly created.
func (m *Manager) Write(rel, content string) (Entry, bool, error) {
	abs, clean, err := m.resolve(rel)
	if err != nil {
		return Entry{}, false, err
	}
	if clean == "" {
		return Entry{}, false, fmt.Errorf("%w: cannot write the root directory", ErrInvalidPath)
	}
	if int64(len(content)) > m.maxWrite {
		return Entry{}, false, fmt.Errorf("%w: content exceeds the %d byte editor limit", ErrTooLarge, m.maxWrite)
	}
	created := true
	perm := os.FileMode(0o644)
	if info, statErr := os.Lstat(abs); statErr == nil {
		if info.IsDir() {
			return Entry{}, false, fmt.Errorf("%w: %q is a directory", ErrInvalidPath, clean)
		}
		created = false
		perm = info.Mode().Perm()
	} else if !os.IsNotExist(statErr) {
		return Entry{}, false, statErr
	}
	dir := filepath.Dir(abs)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Entry{}, false, err
	}
	// Atomic replace: write a sibling temp file and rename it into place.
	tmp, err := os.CreateTemp(dir, ".opsbay-write-*")
	if err != nil {
		return Entry{}, false, err
	}
	tmpName := tmp.Name()
	if _, err := tmp.WriteString(content); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return Entry{}, false, err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return Entry{}, false, err
	}
	if err := os.Chmod(tmpName, perm); err != nil {
		_ = os.Remove(tmpName)
		return Entry{}, false, err
	}
	if err := os.Rename(tmpName, abs); err != nil {
		_ = os.Remove(tmpName)
		return Entry{}, false, err
	}
	e, err := entryFor(abs, clean)
	if err != nil {
		return Entry{}, created, err
	}
	return e, created, nil
}

// Mkdir creates a directory (including parents).
func (m *Manager) Mkdir(rel string) (Entry, error) {
	abs, clean, err := m.resolve(rel)
	if err != nil {
		return Entry{}, err
	}
	if clean == "" {
		return Entry{}, fmt.Errorf("%w: the root directory already exists", ErrConflict)
	}
	if _, statErr := os.Lstat(abs); statErr == nil {
		return Entry{}, fmt.Errorf("%w: %q already exists", ErrConflict, clean)
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return Entry{}, err
	}
	return entryFor(abs, clean)
}

// Rename moves or renames an entry. The destination must not exist yet.
func (m *Manager) Rename(from, to string) (Entry, error) {
	fromAbs, fromClean, err := m.resolve(from)
	if err != nil {
		return Entry{}, err
	}
	toAbs, toClean, err := m.resolve(to)
	if err != nil {
		return Entry{}, err
	}
	if fromClean == "" || toClean == "" {
		return Entry{}, fmt.Errorf("%w: cannot rename the root directory", ErrInvalidPath)
	}
	if fromClean == toClean {
		return entryFor(fromAbs, fromClean)
	}
	if _, statErr := os.Lstat(fromAbs); statErr != nil {
		if os.IsNotExist(statErr) {
			return Entry{}, ErrNotFound
		}
		return Entry{}, statErr
	}
	if _, statErr := os.Lstat(toAbs); statErr == nil {
		return Entry{}, fmt.Errorf("%w: %q already exists", ErrConflict, toClean)
	}
	if err := os.MkdirAll(filepath.Dir(toAbs), 0o755); err != nil {
		return Entry{}, err
	}
	if err := os.Rename(fromAbs, toAbs); err != nil {
		return Entry{}, err
	}
	return entryFor(toAbs, toClean)
}

// Chmod applies an octal permission mode ("0644", "644", "0o644") to a path.
func (m *Manager) Chmod(rel, mode string) (Entry, error) {
	abs, clean, err := m.resolve(rel)
	if err != nil {
		return Entry{}, err
	}
	if clean == "" {
		return Entry{}, fmt.Errorf("%w: cannot chmod the root directory", ErrInvalidPath)
	}
	perm, err := ParseMode(mode)
	if err != nil {
		return Entry{}, err
	}
	if _, statErr := os.Lstat(abs); statErr != nil {
		if os.IsNotExist(statErr) {
			return Entry{}, ErrNotFound
		}
		return Entry{}, statErr
	}
	if err := os.Chmod(abs, perm); err != nil {
		return Entry{}, err
	}
	return entryFor(abs, clean)
}

// ParseMode parses an octal permission string into a FileMode.
func ParseMode(mode string) (os.FileMode, error) {
	s := strings.TrimSpace(strings.ToLower(mode))
	s = strings.TrimPrefix(s, "0o")
	if s == "" {
		return 0, fmt.Errorf("%w: mode is required", ErrInvalidPath)
	}
	v, err := strconv.ParseUint(s, 8, 32)
	if err != nil {
		return 0, fmt.Errorf("%w: mode %q is not a valid octal permission", ErrInvalidPath, mode)
	}
	if v > 0o7777 {
		return 0, fmt.Errorf("%w: mode %q is out of range", ErrInvalidPath, mode)
	}
	return os.FileMode(v), nil
}

// Delete removes a file or directory. Directories need recursive=true unless
// they are empty.
func (m *Manager) Delete(rel string, recursive bool) error {
	abs, clean, err := m.resolve(rel)
	if err != nil {
		return err
	}
	if clean == "" {
		return fmt.Errorf("%w: cannot delete the root directory", ErrInvalidPath)
	}
	info, err := os.Lstat(abs)
	if err != nil {
		if os.IsNotExist(err) {
			return ErrNotFound
		}
		return err
	}
	// Lstat never follows symlinks, so a symlink to a directory is removed as a
	// link and its target is left untouched.
	if info.IsDir() {
		children, readErr := os.ReadDir(abs)
		if readErr != nil {
			return readErr
		}
		if len(children) > 0 {
			if !recursive {
				return fmt.Errorf("%w: %q is not empty", ErrDirNotEmpty, clean)
			}
			return os.RemoveAll(abs)
		}
	}
	return os.Remove(abs)
}

// UploadFile is one file handed to Upload.
type UploadFile struct {
	Name   string
	Reader io.Reader
}

// Upload stores uploaded files inside dir. Names are reduced to their base name
// so a client cannot escape the destination directory.
func (m *Manager) Upload(dirRel string, uploads []UploadFile) ([]Entry, error) {
	dirAbs, dirClean, err := m.resolve(dirRel)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(dirAbs)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%w: %q is not a directory", ErrInvalidPath, dirClean)
	}
	if len(uploads) == 0 {
		return nil, fmt.Errorf("%w: no files were uploaded", ErrInvalidPath)
	}
	entries := make([]Entry, 0, len(uploads))
	for _, up := range uploads {
		name := sanitizeUploadName(up.Name)
		if name == "" {
			return entries, fmt.Errorf("%w: %q is not a valid file name", ErrInvalidPath, up.Name)
		}
		childRel := name
		if dirClean != "" {
			childRel = dirClean + "/" + name
		}
		abs, clean, resolveErr := m.resolve(childRel)
		if resolveErr != nil {
			return entries, resolveErr
		}
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			return entries, err
		}
		f, createErr := os.OpenFile(abs, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if createErr != nil {
			return entries, createErr
		}
		written, copyErr := io.Copy(f, io.LimitReader(up.Reader, m.maxUpload+1))
		closeErr := f.Close()
		if copyErr != nil {
			_ = os.Remove(abs)
			return entries, copyErr
		}
		if closeErr != nil {
			return entries, closeErr
		}
		if written > m.maxUpload {
			_ = os.Remove(abs)
			return entries, fmt.Errorf("%w: %q exceeds the %d byte upload limit", ErrTooLarge, name, m.maxUpload)
		}
		e, entryErr := entryFor(abs, clean)
		if entryErr != nil {
			return entries, entryErr
		}
		entries = append(entries, e)
	}
	return entries, nil
}

// sanitizeUploadName reduces a client-supplied name to a safe base name.
func sanitizeUploadName(name string) string {
	s := strings.ReplaceAll(strings.TrimSpace(name), "\\", "/")
	if s == "" {
		return ""
	}
	s = path.Base(s)
	if s == "." || s == ".." || s == "/" || strings.ContainsRune(s, 0) {
		return ""
	}
	if len(s) > 255 {
		s = s[:255]
	}
	return s
}

// OpenDownload opens a regular file for streaming to the client.
func (m *Manager) OpenDownload(rel string) (*os.File, Entry, error) {
	abs, clean, err := m.resolve(rel)
	if err != nil {
		return nil, Entry{}, err
	}
	if clean == "" {
		return nil, Entry{}, fmt.Errorf("%w: cannot download the root directory", ErrInvalidPath)
	}
	info, err := os.Stat(abs)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, Entry{}, ErrNotFound
		}
		return nil, Entry{}, err
	}
	if info.IsDir() {
		return nil, Entry{}, fmt.Errorf("%w: %q is a directory", ErrInvalidPath, clean)
	}
	if !info.Mode().IsRegular() {
		return nil, Entry{}, fmt.Errorf("%w: %q", ErrNotRegularFile, clean)
	}
	f, err := os.Open(abs)
	if err != nil {
		return nil, Entry{}, err
	}
	e, err := entryFor(abs, clean)
	if err != nil {
		_ = f.Close()
		return nil, Entry{}, err
	}
	return f, e, nil
}
