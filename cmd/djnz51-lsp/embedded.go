package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/addrummond/djnz51/internal/cpp"
)

// fileURI also handles Windows drive letters. Network files are not supported.
func fileURI(path string) string {
	p := filepath.ToSlash(path)
	if runtime.GOOS == "windows" {
		p = "/" + p
	}
	return (&url.URL{Scheme: "file", Path: p}).String()
}

func headerPath(base, name string, data []byte) string {
	return filepath.Join(base, "djnz51-lsp", "headers", fmt.Sprintf("%x", sha256.Sum256(data)), filepath.Base(name))
}

// Map only snapshots from this compiler version to virtual include names.
var embeddedNames = sync.OnceValue(func() map[string]string {
	names := map[string]string{}
	for _, name := range cpp.Headers() {
		if text, err := cpp.HeaderText(name); err == nil {
			names[headerPath("", name, []byte(text))] = name
		}
	}
	return names
})

func cachedHeader(path string) string {
	if filepath.Base(filepath.Dir(filepath.Dir(path))) != "headers" {
		return ""
	}
	base, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	rel, err := filepath.Rel(base, path)
	if err != nil {
		return ""
	}
	return embeddedNames()[rel]
}

// materialize creates a stable file: target usable by clients without a custom
// content provider. Only pass names and bytes obtained from the embedded FS.
// Versions coexist, so an upgrade cannot change an editor's open document.
func materialize(name string, data []byte) (string, error) {
	if name == "." || !fs.ValidPath(name) || strings.ContainsAny(name, "\\:\x00") {
		return "", fmt.Errorf("invalid header name %q", name)
	}
	base, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	path := headerPath(base, name, data)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	// Never open an existing entry for writing or follow a link to read it.
	if info, e := os.Lstat(path); e == nil && info.Mode().IsRegular() && info.Size() == int64(len(data)) && info.Mode().Perm()&0222 == 0 {
		if existing, e := os.ReadFile(path); e == nil && bytes.Equal(existing, data) {
			return fileURI(path), nil
		}
	}
	f, err := os.CreateTemp(dir, ".header-")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Chmod(0444)
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		return "", err
	}
	return fileURI(path), nil
}
