// Package clang prepares freestanding Clang checks and editor databases.
package clang

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/addrummond/djnz51/internal/cpp"
	"github.com/addrummond/djnz51/internal/target"
)

//go:embed prelude.h
var prelude []byte

//go:embed stdarg.h
var stdarg []byte

type command struct {
	Directory string   `json:"directory"`
	File      string   `json:"file"`
	Arguments []string `json:"arguments"`
}

type Options struct {
	Target                   target.Profile
	Includes, Defines, Extra []string
	Database                 string
	Check, Analyze           bool
}

// Run uses identical arguments for the editor and the command line. Only
// database builds need persistent headers, and they don't require Clang.
func Run(files []string, opts Options) error {
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	root := opts.Database
	if root == "" {
		root, err = os.MkdirTemp("", "djnz51-clang-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(root)
	} else {
		root, err = filepath.Abs(root)
		if err != nil {
			return err
		}
	}
	db := filepath.Join(root, "compile_commands.json")
	inc := filepath.Join(root, ".djnz51-clang")
	if data, e := os.ReadFile(db); e == nil {
		var old []command
		if json.Unmarshal(data, &old) != nil || len(old) == 0 || !generated(old) {
			return fmt.Errorf("refusing to replace unrelated %s; choose another -clang-db directory", db)
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	if err := headers(inc); err != nil {
		return err
	}
	args := []string{
		"clang", "--target=msp430", "-x", "c", "-std=c2x", "-ffreestanding", "-nostdinc",
		"-funsigned-char", "-fshort-enums", "-fpack-struct=1", "-fwrapv",
		"-Wall", "-Wextra", "-Wno-unknown-attributes",
		"-UMSP430", "-U__MSP430__", "-D__DJNZ51__=1", "-D__STDC_NO_COMPLEX__=1", "-D__STDC_NO_THREADS__=1",
		"-isystem", inc, "-include", filepath.Join(inc, "prelude.h")}
	for _, dir := range opts.Includes {
		args = append(args, "-I", dir)
	}
	for _, def := range append(opts.Target.Defines(), opts.Defines...) {
		if strings.HasPrefix(def, "__DJNZ51_THREADS=") {
			args = append(args, "-U__STDC_NO_THREADS__")
		}
		args = append(args, "-D"+def)
	}
	args = append(args, opts.Extra...)
	args = args[:len(args):len(args)]
	var cmds []command
	for _, file := range files {
		abs, err := filepath.Abs(file)
		if err != nil {
			return err
		}
		cmds = append(cmds, command{cwd, abs, append(args, "-fsyntax-only", abs)})
	}
	if opts.Database != "" {
		data, err := json.MarshalIndent(cmds, "", "  ")
		if err != nil {
			return err
		}
		if err := write(db, append(data, '\n')); err != nil {
			return err
		}
	}
	if opts.Check || opts.Analyze {
		failed := 0
		for _, cmd := range cmds {
			flags := cmd.Arguments[1:]
			if opts.Analyze {
				// Keep editor commands in syntax-only mode even when the
				// same invocation requests a path-sensitive analysis.
				flags = append(args[1:], "--analyze", "-Xanalyzer", "-analyzer-output=text", cmd.File)
			}
			c := exec.Command(cmd.Arguments[0], flags...)
			c.Stdout, c.Stderr = os.Stdout, os.Stderr
			if err := c.Run(); err != nil {
				if _, ok := err.(*exec.ExitError); !ok {
					return err
				}
				failed++
			}
		}
		if failed != 0 {
			return fmt.Errorf("clang failed for %d of %d source files", failed, len(files))
		}
	}
	return nil
}

func generated(cmds []command) bool {
	for _, cmd := range cmds {
		found := false
		for _, arg := range cmd.Arguments {
			if strings.HasSuffix(filepath.ToSlash(arg), "/.djnz51-clang/prelude.h") {
				found = true
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// Write via rename so clangd never reads a partial file.
func write(path string, data []byte) error {
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, data) {
		return nil
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if e := f.Close(); err != nil {
		return err
	} else if e != nil {
		return e
	}
	return os.Rename(f.Name(), path)
}

func headers(dir string) error {
	if st, err := os.Lstat(dir); err == nil && !st.IsDir() {
		return fmt.Errorf("expected a directory at %s", dir)
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	if err := write(filepath.Join(dir, "prelude.h"), prelude); err != nil {
		return err
	}
	headers := cpp.Headers()
	return fs.WalkDir(headers, "include", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := strings.TrimPrefix(path, "include/")
		if path == "include" {
			return nil
		}
		if entry.IsDir() {
			return os.MkdirAll(filepath.Join(dir, name), 0755)
		}
		data, err := headers.ReadFile(path)
		if err != nil {
			return err
		}
		switch name {
		case "stdarg.h":
			data = stdarg
		case "efm8sb1.h", "efm8bb3.h", "efm8lb1.h", "efm8ub1.h", "efm8ub2.h":
			data = bytes.ReplaceAll(data, []byte("]] volatile "), []byte("]] extern volatile "))
		}
		return write(filepath.Join(dir, name), data)
	})
}
