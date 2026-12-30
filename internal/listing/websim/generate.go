//go:build ignore

// Regenerate the offline debugger and its matching Go JavaScript runtime.
// Run with the tool versions in .tool-versions to reproduce the checked-in files.
package main

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

func check(err error) {
	if err != nil {
		panic(err)
	}
}

func main() {
	tmp, err := os.MkdirTemp("", "websim-")
	check(err)
	defer os.RemoveAll(tmp)
	path := filepath.Join(tmp, "sim.wasm")
	// Each host releases the entire CPU instance at the end of a session.
	cmd := exec.Command("tinygo", "build", "-target=wasm-unknown", "-gc=leaking", "-no-debug", "-opt=2", "-panic=trap", "-o", path, "./websim")
	cmd.Stderr = os.Stderr
	check(cmd.Run())
	data, err := os.ReadFile(path)
	check(err)
	var compressed bytes.Buffer
	w, err := gzip.NewWriterLevel(&compressed, gzip.BestCompression)
	check(err)
	_, err = w.Write(data)
	check(err)
	check(w.Close())
	check(os.WriteFile("assets/sim.wasm.gz", compressed.Bytes(), 0644))

	license, err := os.ReadFile(filepath.Join(runtime.GOROOT(), "LICENSE"))
	check(err)
	tinyLicense, err := os.ReadFile("websim/LICENSE.tinygo")
	check(err)
	root, err := exec.Command("tinygo", "env", "TINYGOROOT").Output()
	check(err)
	shim, err := os.ReadFile(filepath.Join(strings.TrimSpace(string(root)), "targets", "wasm_exec.js"))
	check(err)
	runtimeJS := fmt.Sprintf("/*\n%s\n%s*/\n%s", license, tinyLicense, shim)
	check(os.WriteFile("assets/wasm_exec.js", []byte(runtimeJS), 0644))
}
