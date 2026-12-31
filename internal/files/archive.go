package files

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Archive formats understood by Compress/Extract.
const (
	FormatTarGz = "tar.gz"
	FormatZip   = "zip"
)

// NormalizeFormat maps a user-supplied format string onto a canonical value.
func NormalizeFormat(format string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(strings.TrimPrefix(format, "."))) {
	case "tar.gz", "tgz":
		return FormatTarGz, nil
	case "zip":
		return FormatZip, nil
	default:
		return "", fmt.Errorf("%w: %q (supported: tar.gz, zip)", ErrUnsupportedArchive, format)
	}
}

// formatForPath infers the archive format from a file name.
func formatForPath(name string) (string, error) {
	lower := strings.ToLower(name)
	switch {
	case strings.HasSuffix(lower, ".tar.gz"), strings.HasSuffix(lower, ".tgz"):
		return FormatTarGz, nil
	case strings.HasSuffix(lower, ".zip"):
		return FormatZip, nil
	case strings.HasSuffix(lower, ".tar"):
		return "tar", nil
	default:
		return "", fmt.Errorf("%w: %q", ErrUnsupportedArchive, name)
	}
}

// Compress bundles the given relative paths into a new archive at dest.
// The archive is written to a temp file first and renamed into place so a
// failure never leaves a half-written file behind.
func (m *Manager) Compress(paths []string, dest, format string) (Entry, error) {
	if len(paths) == 0 {
		return Entry{}, fmt.Errorf("%w: at least one path is required", ErrInvalidPath)
	}
	fmtName, err := NormalizeFormat(format)
	if err != nil {
		return Entry{}, err
	}
	destAbs, destClean, err := m.resolve(dest)
	if err != nil {
		return Entry{}, err
	}
	if destClean == "" {
		return Entry{}, fmt.Errorf("%w: the archive needs a file name", ErrInvalidPath)
	}
	if _, statErr := os.Lstat(destAbs); statErr == nil {
		return Entry{}, fmt.Errorf("%w: %q already exists", ErrConflict, destClean)
	}
	if err := os.MkdirAll(filepath.Dir(destAbs), 0o755); err != nil {
		return Entry{}, err
	}

	// Collect the source entries (absolute path + archive-relative name).
	var sources []archiveSource
	for _, p := range paths {
		abs, clean, resolveErr := m.resolve(p)
		if resolveErr != nil {
			return Entry{}, resolveErr
		}
		if clean == "" {
			return Entry{}, fmt.Errorf("%w: cannot archive the root directory", ErrInvalidPath)
		}
		if _, statErr := os.Lstat(abs); statErr != nil {
			if os.IsNotExist(statErr) {
				return Entry{}, fmt.Errorf("%w: %q", ErrNotFound, clean)
			}
			return Entry{}, statErr
		}
		sources = append(sources, archiveSource{abs: abs, name: clean})
	}

	tmp, err := os.CreateTemp(filepath.Dir(destAbs), ".opsbay-archive-*")
	if err != nil {
		return Entry{}, err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}

	switch fmtName {
	case FormatTarGz:
		err = writeTarGz(tmp, sources)
	default:
		err = writeZip(tmp, sources)
	}
	if err != nil {
		cleanup()
		return Entry{}, err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return Entry{}, err
	}
	if err := os.Chmod(tmpName, 0o644); err != nil {
		_ = os.Remove(tmpName)
		return Entry{}, err
	}
	if err := os.Rename(tmpName, destAbs); err != nil {
		_ = os.Remove(tmpName)
		return Entry{}, err
	}
	return entryFor(destAbs, destClean)
}

type archiveSource struct {
	abs  string
	name string
}

func writeTarGz(w io.Writer, sources []archiveSource) error {
	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	for _, src := range sources {
		err := filepath.WalkDir(src.abs, func(p string, d os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.Type()&os.ModeSymlink != 0 {
				return nil // never archive symlinks: they may point outside the jail
			}
			info, infoErr := d.Info()
			if infoErr != nil {
				return infoErr
			}
			rel, relErr := filepath.Rel(src.abs, p)
			if relErr != nil {
				return relErr
			}
			name := src.name
			if rel != "." {
				name = path.Join(src.name, filepath.ToSlash(rel))
			}
			hdr, hdrErr := tar.FileInfoHeader(info, "")
			if hdrErr != nil {
				return hdrErr
			}
			hdr.Name = name
			if info.IsDir() && !strings.HasSuffix(hdr.Name, "/") {
				hdr.Name += "/"
			}
			if err := tw.WriteHeader(hdr); err != nil {
				return err
			}
			if info.IsDir() || !info.Mode().IsRegular() {
				return nil
			}
			f, openErr := os.Open(p)
			if openErr != nil {
				return openErr
			}
			_, copyErr := io.Copy(tw, f)
			closeErr := f.Close()
			if copyErr != nil {
				return copyErr
			}
			return closeErr
		})
		if err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return gz.Close()
}

func writeZip(w io.Writer, sources []archiveSource) error {
	zw := zip.NewWriter(w)
	for _, src := range sources {
		err := filepath.WalkDir(src.abs, func(p string, d os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.Type()&os.ModeSymlink != 0 {
				return nil
			}
			info, infoErr := d.Info()
			if infoErr != nil {
				return infoErr
			}
			rel, relErr := filepath.Rel(src.abs, p)
			if relErr != nil {
				return relErr
			}
			name := src.name
			if rel != "." {
				name = path.Join(src.name, filepath.ToSlash(rel))
			}
			if info.IsDir() {
				if !strings.HasSuffix(name, "/") {
					name += "/"
				}
				_, createErr := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
				return createErr
			}
			if !info.Mode().IsRegular() {
				return nil
			}
			hdr, hdrErr := zip.FileInfoHeader(info)
			if hdrErr != nil {
				return hdrErr
			}
			hdr.Name = name
			hdr.Method = zip.Deflate
			fw, createErr := zw.CreateHeader(hdr)
			if createErr != nil {
				return createErr
			}
			f, openErr := os.Open(p)
			if openErr != nil {
				return openErr
			}
			_, copyErr := io.Copy(fw, f)
			closeErr := f.Close()
			if copyErr != nil {
				return copyErr
			}
			return closeErr
		})
		if err != nil {
			return err
		}
	}
	return zw.Close()
}

// Extract unpacks an archive into dest (the archive's own directory when dest
// is empty). Entry names are validated before anything is written, so a
// zip-slip archive is rejected wholesale.
func (m *Manager) Extract(rel, destRel string) (int, string, error) {
	abs, clean, err := m.resolve(rel)
	if err != nil {
		return 0, "", err
	}
	if clean == "" {
		return 0, "", fmt.Errorf("%w: cannot extract the root directory", ErrInvalidPath)
	}
	info, err := os.Stat(abs)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, "", ErrNotFound
		}
		return 0, "", err
	}
	if info.IsDir() {
		return 0, "", fmt.Errorf("%w: %q is a directory", ErrInvalidPath, clean)
	}
	format, err := formatForPath(filepath.Base(abs))
	if err != nil {
		return 0, "", err
	}
	if strings.TrimSpace(destRel) == "" {
		destRel = parentOf(clean)
	}
	destAbs, destClean, err := m.resolve(destRel)
	if err != nil {
		return 0, "", err
	}
	if err := os.MkdirAll(destAbs, 0o755); err != nil {
		return 0, "", err
	}

	var count int
	switch format {
	case FormatZip:
		count, err = m.extractZip(abs, destAbs)
	case FormatTarGz:
		count, err = m.extractTar(abs, destAbs, true)
	default:
		count, err = m.extractTar(abs, destAbs, false)
	}
	if err != nil {
		return count, destClean, err
	}
	return count, destClean, nil
}

// safeEntryName validates an archive member name and returns it cleaned.
func safeEntryName(raw string) (string, error) {
	if strings.ContainsRune(raw, 0) {
		return "", fmt.Errorf("%w: archive entry contains a NUL byte", ErrInvalidArchive)
	}
	s := strings.ReplaceAll(raw, "\\", "/")
	s = strings.TrimPrefix(s, "./")
	if s == "" || s == "." {
		return "", nil
	}
	if strings.HasPrefix(s, "/") {
		return "", fmt.Errorf("%w: archive entry %q is absolute", ErrInvalidArchive, raw)
	}
	for _, seg := range strings.Split(s, "/") {
		if seg == ".." {
			return "", fmt.Errorf("%w: archive entry %q escapes the destination", ErrInvalidArchive, raw)
		}
	}
	c := strings.TrimPrefix(path.Clean("/"+s), "/")
	if c == "" || c == "." {
		return "", nil
	}
	return c, nil
}

// extractZip unpacks a zip archive with entry validation and size caps.
func (m *Manager) extractZip(archiveAbs, destAbs string) (int, error) {
	zr, err := zip.OpenReader(archiveAbs)
	if err != nil {
		return 0, fmt.Errorf("%w: %v", ErrInvalidArchive, err)
	}
	defer func() { _ = zr.Close() }()

	if len(zr.File) > m.maxExtractFiles {
		return 0, fmt.Errorf("%w: archive contains more than %d entries", ErrInvalidArchive, m.maxExtractFiles)
	}
	// Validate every name up-front so a hostile archive is rejected before any
	// file is created.
	for _, f := range zr.File {
		if _, err := safeEntryName(f.Name); err != nil {
			return 0, err
		}
	}

	var total int64
	count := 0
	for _, f := range zr.File {
		clean, err := safeEntryName(f.Name)
		if err != nil {
			return count, err
		}
		if clean == "" {
			continue
		}
		target, err := m.resolveTarget(destAbs, clean)
		if err != nil {
			return count, err
		}
		mode := f.Mode()
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return count, err
			}
			continue
		}
		if !mode.IsRegular() {
			continue // skip device nodes, fifos and symlinks
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return count, err
		}
		rc, err := f.Open()
		if err != nil {
			return count, fmt.Errorf("%w: %v", ErrInvalidArchive, err)
		}
		written, copyErr := m.writeExtracted(target, rc, &total)
		closeErr := rc.Close()
		if copyErr != nil {
			return count, copyErr
		}
		if closeErr != nil {
			return count, closeErr
		}
		if written {
			count++
		}
	}
	return count, nil
}

// extractTar unpacks a (optionally gzip-compressed) tar archive.
func (m *Manager) extractTar(archiveAbs, destAbs string, gzipped bool) (int, error) {
	f, err := os.Open(archiveAbs)
	if err != nil {
		return 0, err
	}
	defer func() { _ = f.Close() }()

	var reader io.Reader = f
	if gzipped {
		gz, gzErr := gzip.NewReader(f)
		if gzErr != nil {
			return 0, fmt.Errorf("%w: %v", ErrInvalidArchive, gzErr)
		}
		defer func() { _ = gz.Close() }()
		reader = gz
	}
	tr := tar.NewReader(reader)

	var total int64
	count := 0
	entries := 0
	for {
		hdr, nextErr := tr.Next()
		if nextErr == io.EOF {
			break
		}
		if nextErr != nil {
			return count, fmt.Errorf("%w: %v", ErrInvalidArchive, nextErr)
		}
		entries++
		if entries > m.maxExtractFiles {
			return count, fmt.Errorf("%w: archive contains more than %d entries", ErrInvalidArchive, m.maxExtractFiles)
		}
		clean, nameErr := safeEntryName(hdr.Name)
		if nameErr != nil {
			return count, nameErr
		}
		if clean == "" {
			continue
		}
		target, targetErr := m.resolveTarget(destAbs, clean)
		if targetErr != nil {
			return count, targetErr
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return count, err
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return count, err
			}
			written, copyErr := m.writeExtracted(target, tr, &total)
			if copyErr != nil {
				return count, copyErr
			}
			if written {
				count++
			}
		default:
			// Symlinks, hard links and special files are skipped on purpose.
		}
	}
	return count, nil
}

// resolveTarget joins a validated relative name onto destAbs and re-checks
// containment so nothing can be written outside the jail.
func (m *Manager) resolveTarget(destAbs, clean string) (string, error) {
	target := filepath.Join(destAbs, filepath.FromSlash(clean))
	if !m.within(target) {
		return "", fmt.Errorf("%w: archive entry escapes the destination", ErrInvalidArchive)
	}
	real, err := m.resolveExisting(target)
	if err != nil {
		return "", err
	}
	if !m.within(real) {
		return "", fmt.Errorf("%w: archive entry escapes the file manager root", ErrInvalidArchive)
	}
	return target, nil
}

// writeExtracted streams one archive member to disk, enforcing the total
// uncompressed size cap. It reports whether a file was actually written.
func (m *Manager) writeExtracted(target string, r io.Reader, total *int64) (bool, error) {
	remaining := m.maxExtract - *total
	if remaining <= 0 {
		return false, fmt.Errorf("%w: extraction exceeds the %d byte limit", ErrTooLarge, m.maxExtract)
	}
	out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return false, err
	}
	n, copyErr := io.Copy(out, io.LimitReader(r, remaining+1))
	closeErr := out.Close()
	*total += n
	if copyErr != nil {
		_ = os.Remove(target)
		return false, copyErr
	}
	if closeErr != nil {
		return false, closeErr
	}
	if n > remaining {
		_ = os.Remove(target)
		return false, fmt.Errorf("%w: extraction exceeds the %d byte limit", ErrTooLarge, m.maxExtract)
	}
	return true, nil
}
