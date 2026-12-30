package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRobustDiagnostics(t *testing.T) {
	for _, pair := range [][2]string{
		{"int a=1;", "int a=;"},
		{"int a;", "int int a;"},
		{"int a[]={1};", "int a[]={1;"},
		{"int f(int);", "int f(int); char f(int);"},
		{"struct S {int x;};", "struct S; int n=sizeof(struct S);"},
		{"int a=F(3);", "int a=F(3,4);"},
		{"int a=F(3);", "int a=F("},
	} {
		dir := t.TempDir()
		path, out := filepath.Join(dir, "bad.c"), filepath.Join(dir, "image.hex")
		compile := func(line string) error {
			if err := os.WriteFile(path, []byte("#define F(x) (x)\n"+line+"\nvoid main(void){}"), 0600); err != nil {
				t.Fatal(err)
			}
			return runDevice([]string{"-o", out, path})
		}
		err := compile(pair[1])
		if err == nil || !strings.Contains(err.Error(), "bad.c:2") || strings.Count(err.Error(), "\n") > 20 {
			t.Errorf("%s: %v", pair[1], err)
		}
		if _, err = os.Stat(out); !os.IsNotExist(err) {
			t.Fatal("invalid program published an image", err)
		}
		if err = compile(pair[0]); err != nil {
			t.Fatal(err)
		}
		if info, err := os.Stat(out); err != nil || info.Size() == 0 {
			t.Fatal("recovery did not produce image", err)
		}
	}
}

func TestRobustNesting(t *testing.T) {
	if os.Getenv("DJNZ51_NEST_CHILD") == "1" {
		dir := t.TempDir()
		for _, depth := range []int{16, 128, 512} {
			path := filepath.Join(dir, "nested.c")
			src := "int a=" + strings.Repeat("(", depth) + "1" + strings.Repeat(")", depth-1) + ";\nvoid main(void){}"
			if err := os.WriteFile(path, []byte(src), 0600); err != nil {
				t.Fatal(err)
			}
			if err := runDevice([]string{"-o", filepath.Join(dir, "nested.hex"), path}); err == nil || strings.Count(err.Error(), "\n") > 32 {
				t.Fatal(err)
			}
		}
		return
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestRobustNesting$")
	cmd.Env = append(os.Environ(), "DJNZ51_NEST_CHILD=1")
	if log, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, log)
	}
}
