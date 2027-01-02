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
)

// fileURI also handles Windows drive letters. Network files are not supported.
func fileURI(path string) string {
	p := filepath.ToSlash(path)
	if runtime.GOOS == "windows" {
		p = "/" + p
	}
	return (&url.URL{Scheme: "file", Path: p}).String()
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
	dir := filepath.Join(base, "djnz51-lsp", "headers", fmt.Sprintf("%x", sha256.Sum256(data)))
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, filepath.Base(name))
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
