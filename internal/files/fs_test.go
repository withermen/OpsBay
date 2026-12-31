package files

import (
	"archive/zip"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newTestManager(t *testing.T, opts Options) *Manager {
	t.Helper()
	if opts.Root == "" {
		opts.Root = t.TempDir()
	}
	m, err := New(opts)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return m
}

func TestNewCreatesRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "nested", "files")
	m, err := New(Options{Root: root})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if st, err := os.Stat(m.Root()); err != nil || !st.IsDir() {
		t.Fatalf("root not created: %v", err)
	}
}

func TestNewRejectsEmptyRoot(t *testing.T) {
	if _, err := New(Options{Root: "   "}); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("want ErrInvalidPath, got %v", err)
	}
}

func TestCleanRel(t *testing.T) {
	cases := []struct {
		in   string
		want string
		bad  bool
	}{
		{"", "", false},
		{".", "", false},
		{"/", "", false},
		{"a/b.txt", "a/b.txt", false},
		{"/a/b.txt", "a/b.txt", false},
		{"./a//b.txt", "a/b.txt", false},
		{`a\b.txt`, "a/b.txt", false},
		{"../etc/passwd", "", true},
		{"a/../../etc", "", true},
		{"a\x00b", "", true},
	}
	for _, tc := range cases {
		got, err := CleanRel(tc.in)
		if tc.bad {
			if !errors.Is(err, ErrInvalidPath) {
				t.Errorf("CleanRel(%q): want ErrInvalidPath, got %q / %v", tc.in, got, err)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("CleanRel(%q) = %q, %v; want %q", tc.in, got, err, tc.want)
		}
	}
}

func TestListSortsDirsFirstAndSkipsHidden(t *testing.T) {
	m := newTestManager(t, Options{})
	if _, _, err := m.Write("zeta.txt", "z"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.Write("alpha.txt", "a"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Mkdir("beta"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.Write(".secret", "s"); err != nil {
		t.Fatal(err)
	}

	listing, err := m.List("", false)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if listing.Total != 3 {
		t.Fatalf("want 3 visible entries, got %d (%+v)", listing.Total, listing.Entries)
	}
	if !listing.Entries[0].IsDir || listing.Entries[0].Name != "beta" {
		t.Errorf("first entry should be the directory, got %+v", listing.Entries[0])
	}
	if listing.Entries[1].Name != "alpha.txt" || listing.Entries[2].Name != "zeta.txt" {
		t.Errorf("files should be sorted by name: %+v", listing.Entries)
	}
	if listing.Parent != "" {
		t.Errorf("root parent should be empty, got %q", listing.Parent)
	}

	all, err := m.List("", true)
	if err != nil {
		t.Fatal(err)
	}
	if all.Total != 4 {
		t.Errorf("hidden listing should include .secret, got %d", all.Total)
	}
}

func TestListSubdirParent(t *testing.T) {
	m := newTestManager(t, Options{})
	if _, err := m.Mkdir("a/b"); err != nil {
		t.Fatal(err)
	}
	listing, err := m.List("a/b", false)
	if err != nil {
		t.Fatal(err)
	}
	if listing.Path != "a/b" || listing.Parent != "a" {
		t.Errorf("path=%q parent=%q", listing.Path, listing.Parent)
	}
	if _, err := m.List("nope", false); !errors.Is(err, ErrNotFound) {
		t.Errorf("want ErrNotFound, got %v", err)
	}
}

func TestWriteReadRoundTripAndCreatedFlag(t *testing.T) {
	m := newTestManager(t, Options{})
	entry, created, err := m.Write("docs/readme.txt", "hello world")
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
	if !created {
		t.Error("first write should report created=true")
	}
	if entry.Path != "docs/readme.txt" || entry.Size != 11 || entry.Mode != "0644" {
		t.Errorf("unexpected entry: %+v", entry)
	}
	if _, created, err = m.Write("docs/readme.txt", "hello again"); err != nil || created {
		t.Errorf("second write: created=%v err=%v", created, err)
	}
	content, err := m.Read("docs/readme.txt")
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if content.Content != "hello again" || content.Binary || content.Truncated {
		t.Errorf("unexpected content: %+v", content)
	}
	if content.Size != 11 {
		t.Errorf("size=%d", content.Size)
	}
}

func TestWriteRejectsOversize(t *testing.T) {
	m := newTestManager(t, Options{MaxWriteBytes: 16})
	if _, _, err := m.Write("big.txt", strings.Repeat("x", 17)); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("want ErrTooLarge, got %v", err)
	}
}

func TestReadFlagsBinaryAndTruncation(t *testing.T) {
	m := newTestManager(t, Options{MaxReadBytes: 8})
	if _, _, err := m.Write("bin.dat", "abc\x00def"); err != nil {
		t.Fatal(err)
	}
	c, err := m.Read("bin.dat")
	if err != nil {
		t.Fatal(err)
	}
	if !c.Binary || c.Content != "" {
		t.Errorf("binary file should be flagged with empty content: %+v", c)
	}

	if _, _, err := m.Write("long.txt", strings.Repeat("a", 40)); err != nil {
		t.Fatal(err)
	}
	c, err = m.Read("long.txt")
	if err != nil {
		t.Fatal(err)
	}
	if !c.Truncated || len(c.Content) != 8 {
		t.Errorf("want truncated content of 8 bytes, got %d (truncated=%v)", len(c.Content), c.Truncated)
	}
}

func TestReadRejectsDirectory(t *testing.T) {
	m := newTestManager(t, Options{})
	if _, err := m.Mkdir("dir"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Read("dir"); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("want ErrInvalidPath, got %v", err)
	}
}

func TestMkdirConflictAndRename(t *testing.T) {
	m := newTestManager(t, Options{})
	if _, err := m.Mkdir("a"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Mkdir("a"); !errors.Is(err, ErrConflict) {
		t.Fatalf("want ErrConflict, got %v", err)
	}
	if _, _, err := m.Write("a/file.txt", "x"); err != nil {
		t.Fatal(err)
	}
	entry, err := m.Rename("a/file.txt", "a/renamed.txt")
	if err != nil {
		t.Fatalf("Rename: %v", err)
	}
	if entry.Path != "a/renamed.txt" || entry.Name != "renamed.txt" {
		t.Errorf("unexpected entry: %+v", entry)
	}
	if _, err := m.Rename("a/renamed.txt", "a/file.txt"); err != nil {
		t.Fatalf("rename back: %v", err)
	}
	if _, err := m.Rename("a/file.txt", "a/renamed.txt"); err != nil {
		t.Fatalf("rename forward: %v", err)
	}
	// Destination exists now.
	if _, _, err := m.Write("a/other.txt", "y"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Rename("a/other.txt", "a/renamed.txt"); !errors.Is(err, ErrConflict) {
		t.Fatalf("want ErrConflict, got %v", err)
	}
	if _, err := m.Rename("missing.txt", "x.txt"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestChmodAndParseMode(t *testing.T) {
	m := newTestManager(t, Options{})
	if _, _, err := m.Write("script.sh", "#!/bin/sh\n"); err != nil {
		t.Fatal(err)
	}
	entry, err := m.Chmod("script.sh", "0755")
	if err != nil {
		t.Fatalf("Chmod: %v", err)
	}
	if entry.Mode != "0755" {
		t.Errorf("mode=%q, want 0755", entry.Mode)
	}
	if _, err := m.Chmod("script.sh", "999"); !errors.Is(err, ErrInvalidPath) {
		t.Errorf("want ErrInvalidPath for bad mode, got %v", err)
	}
	for _, in := range []string{"644", "0644", "0o644", " 0755 "} {
		if _, err := ParseMode(in); err != nil {
			t.Errorf("ParseMode(%q): %v", in, err)
		}
	}
	if _, err := ParseMode(""); !errors.Is(err, ErrInvalidPath) {
		t.Error("empty mode should be rejected")
	}
}

func TestDeleteNonEmptyDirectory(t *testing.T) {
	m := newTestManager(t, Options{})
	if _, _, err := m.Write("dir/file.txt", "x"); err != nil {
		t.Fatal(err)
	}
	if err := m.Delete("dir", false); !errors.Is(err, ErrDirNotEmpty) {
		t.Fatalf("want ErrDirNotEmpty, got %v", err)
	}
	if err := m.Delete("dir", true); err != nil {
		t.Fatalf("recursive delete: %v", err)
	}
	if _, err := m.Stat("dir"); !errors.Is(err, ErrNotFound) {
		t.Errorf("directory should be gone, got %v", err)
	}
	if err := m.Delete("", true); !errors.Is(err, ErrInvalidPath) {
		t.Errorf("deleting the root must be rejected, got %v", err)
	}
}

func TestSymlinkEscapeIsRejected(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("top secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := newTestManager(t, Options{Root: root})
	link := filepath.Join(m.Root(), "escape")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlinks unsupported: %v", err)
	}
	if _, err := m.List("escape", false); !errors.Is(err, ErrInvalidPath) {
		t.Errorf("listing through an escaping symlink must fail, got %v", err)
	}
	if _, err := m.Read("escape/secret.txt"); !errors.Is(err, ErrInvalidPath) {
		t.Errorf("reading through an escaping symlink must fail, got %v", err)
	}
	if _, _, err := m.Write("escape/pwned.txt", "x"); !errors.Is(err, ErrInvalidPath) {
		t.Errorf("writing through an escaping symlink must fail, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(outside, "pwned.txt")); err == nil {
		t.Error("write escaped the jail")
	}
}

func TestSymlinkInsideRootIsAllowed(t *testing.T) {
	m := newTestManager(t, Options{})
	if _, _, err := m.Write("real/file.txt", "inside"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(m.Root(), "real"), filepath.Join(m.Root(), "alias")); err != nil {
		t.Skipf("symlinks unsupported: %v", err)
	}
	c, err := m.Read("alias/file.txt")
	if err != nil {
		t.Fatalf("reading an in-jail symlink should work: %v", err)
	}
	if c.Content != "inside" {
		t.Errorf("content=%q", c.Content)
	}
}

func TestUploadSanitizesNames(t *testing.T) {
	m := newTestManager(t, Options{})
	entries, err := m.Upload("", []UploadFile{
		{Name: "../../evil.txt", Reader: strings.NewReader("payload")},
		{Name: "good.txt", Reader: strings.NewReader("ok")},
	})
	if err != nil {
		t.Fatalf("Upload: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("want 2 entries, got %d", len(entries))
	}
	if entries[0].Name != "evil.txt" || entries[0].Path != "evil.txt" {
		t.Errorf("upload name was not sanitized: %+v", entries[0])
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(m.Root()), "evil.txt")); err == nil {
		t.Error("upload escaped the jail")
	}
	if _, err := m.Upload("", nil); !errors.Is(err, ErrInvalidPath) {
		t.Errorf("empty upload should be rejected, got %v", err)
	}
}

func TestUploadRespectsSizeCap(t *testing.T) {
	m := newTestManager(t, Options{MaxUploadBytes: 8})
	_, err := m.Upload("", []UploadFile{{Name: "big.bin", Reader: strings.NewReader(strings.Repeat("x", 64))}})
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("want ErrTooLarge, got %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(m.Root(), "big.bin")); statErr == nil {
		t.Error("oversized upload should not be left on disk")
	}
}

func TestUsage(t *testing.T) {
	m := newTestManager(t, Options{})
	if _, _, err := m.Write("a.txt", "12345"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.Write("sub/b.txt", "123"); err != nil {
		t.Fatal(err)
	}
	u, err := m.Usage("")
	if err != nil {
		t.Fatalf("Usage: %v", err)
	}
	if u.Files != 2 || u.Dirs != 1 || u.Bytes != 8 {
		t.Errorf("unexpected usage: %+v", u)
	}
}

func TestCompressTarGzAndExtract(t *testing.T) {
	m := newTestManager(t, Options{})
	if _, _, err := m.Write("src/a.txt", "alpha"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.Write("src/nested/b.txt", "beta"); err != nil {
		t.Fatal(err)
	}
	entry, err := m.Compress([]string{"src"}, "out/src.tar.gz", FormatTarGz)
	if err != nil {
		t.Fatalf("Compress: %v", err)
	}
	if entry.Size == 0 {
		t.Error("archive is empty")
	}
	if _, err := m.Compress([]string{"src"}, "out/src.tar.gz", FormatTarGz); !errors.Is(err, ErrConflict) {
		t.Errorf("second compress should conflict, got %v", err)
	}

	count, dest, err := m.Extract("out/src.tar.gz", "restored")
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	if count != 2 || dest != "restored" {
		t.Errorf("count=%d dest=%q", count, dest)
	}
	c, err := m.Read("restored/src/nested/b.txt")
	if err != nil {
		t.Fatalf("extracted file missing: %v", err)
	}
	if c.Content != "beta" {
		t.Errorf("content=%q", c.Content)
	}
}

func TestCompressZipAndExtract(t *testing.T) {
	m := newTestManager(t, Options{})
	if _, _, err := m.Write("one.txt", "1"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Compress([]string{"one.txt"}, "bundle.zip", FormatZip); err != nil {
		t.Fatalf("Compress: %v", err)
	}
	count, _, err := m.Extract("bundle.zip", "unzipped")
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	if count != 1 {
		t.Errorf("count=%d", count)
	}
	if c, err := m.Read("unzipped/one.txt"); err != nil || c.Content != "1" {
		t.Errorf("extracted content: %+v err=%v", c, err)
	}
}

func TestCompressRejectsUnknownFormat(t *testing.T) {
	m := newTestManager(t, Options{})
	if _, _, err := m.Write("a.txt", "x"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Compress([]string{"a.txt"}, "a.rar", "rar"); !errors.Is(err, ErrUnsupportedArchive) {
		t.Fatalf("want ErrUnsupportedArchive, got %v", err)
	}
	if _, _, err := m.Extract("a.txt", ""); !errors.Is(err, ErrUnsupportedArchive) {
		t.Fatalf("want ErrUnsupportedArchive for extract, got %v", err)
	}
}

// TestExtractRejectsZipSlip builds a hostile zip whose entry escapes the
// destination and asserts nothing is written outside the jail.
func TestExtractRejectsZipSlip(t *testing.T) {
	m := newTestManager(t, Options{})
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("../../pwned.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("evil")); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	abs := filepath.Join(m.Root(), "evil.zip")
	if err := os.WriteFile(abs, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, _, err := m.Extract("evil.zip", "out"); !errors.Is(err, ErrInvalidArchive) {
		t.Fatalf("want ErrInvalidArchive, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(m.Root()), "pwned.txt")); err == nil {
		t.Error("zip-slip entry escaped the jail")
	}
	if _, err := os.Stat(filepath.Join(m.Root(), "pwned.txt")); err == nil {
		t.Error("zip-slip entry was written inside the root")
	}
}

func TestExtractRejectsAbsoluteEntry(t *testing.T) {
	m := newTestManager(t, Options{})
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("/etc/pwned.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("evil")); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(m.Root(), "abs.zip"), buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.Extract("abs.zip", "out"); !errors.Is(err, ErrInvalidArchive) {
		t.Fatalf("want ErrInvalidArchive, got %v", err)
	}
}

func TestExtractRejectsCorruptArchive(t *testing.T) {
	m := newTestManager(t, Options{})
	if _, _, err := m.Write("broken.zip", "this is not a zip file"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.Extract("broken.zip", "out"); !errors.Is(err, ErrInvalidArchive) {
		t.Fatalf("want ErrInvalidArchive, got %v", err)
	}
}

func TestExtractRespectsSizeCap(t *testing.T) {
	m := newTestManager(t, Options{MaxExtractBytes: 16})
	if _, _, err := m.Write("big.txt", strings.Repeat("a", 4096)); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Compress([]string{"big.txt"}, "big.zip", FormatZip); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.Extract("big.zip", "out"); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("want ErrTooLarge, got %v", err)
	}
}

func TestOpenDownload(t *testing.T) {
	m := newTestManager(t, Options{})
	if _, _, err := m.Write("dl.txt", "download me"); err != nil {
		t.Fatal(err)
	}
	f, entry, err := m.OpenDownload("dl.txt")
	if err != nil {
		t.Fatalf("OpenDownload: %v", err)
	}
	defer func() { _ = f.Close() }()
	if entry.Name != "dl.txt" || entry.Size != 11 {
		t.Errorf("unexpected entry: %+v", entry)
	}
	if _, _, err := m.OpenDownload(""); !errors.Is(err, ErrInvalidPath) {
		t.Errorf("root download must be rejected, got %v", err)
	}
}

func TestTraversalIsRejectedEverywhere(t *testing.T) {
	m := newTestManager(t, Options{})
	if _, err := m.Mkdir("../escape"); !errors.Is(err, ErrInvalidPath) {
		t.Errorf("Mkdir: %v", err)
	}
	if _, err := m.Stat("../../etc/passwd"); !errors.Is(err, ErrInvalidPath) {
		t.Errorf("Stat: %v", err)
	}
	if _, err := m.List("..", false); !errors.Is(err, ErrInvalidPath) {
		t.Errorf("List: %v", err)
	}
	if err := m.Delete("../x", true); !errors.Is(err, ErrInvalidPath) {
		t.Errorf("Delete: %v", err)
	}
	if _, err := m.Chmod("../x", "0777"); !errors.Is(err, ErrInvalidPath) {
		t.Errorf("Chmod: %v", err)
	}
	if _, err := m.Rename("a", "../b"); !errors.Is(err, ErrInvalidPath) {
		t.Errorf("Rename: %v", err)
	}
}
