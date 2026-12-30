package cpp

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestEmbed(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "main.c")
	inc := filepath.Join(dir, "inc")
	writeFile(t, filepath.Join(dir, "raw"), "\x00\xff\r\n")
	writeFile(t, filepath.Join(inc, "raw"), "A")
	writeFile(t, filepath.Join(dir, "empty"), "")
	writeFile(t, src, `
#line 20 "elsewhere/main.c"
#define FILE_NAME "raw"
#define raw missing
#define PRE prefix((1+2),)
#define N 2
#define CHECK(x) __has_embed(x)
#if !defined(__has_embed) || __has_embed(FILE_NAME) != __STDC_EMBED_FOUND__
#error expected resource
#elif __has_embed("empty") != __STDC_EMBED_EMPTY__ || CHECK("absent") != __STDC_EMBED_NOT_FOUND__
#error bad probe
#elif __has_embed(<raw> limit(0)) != __STDC_EMBED_EMPTY__ || __has_embed("raw" vendor::unknown(1))
#error bad parameters
#endif
#embed FILE_NAME PRE suffix(, 7) limit(N+1) if_empty(0)
#embed <raw>
#embed "raw"
#embed "empty" prefix(1) suffix(2) if_empty((3,4))
#embed "raw" __limit__(0) __if_empty__(5)
#if 0
#embed "absent"
#endif
`)
	got := strings.TrimSpace(process(t, src, []string{inc}, nil))
	if !strings.HasSuffix(got, "(1+2), 0,255,13 , 7\n65\n0,255,13,10\n(3,4)\n5") {
		t.Fatal(got)
	}
}

func TestEmbedDiagnostics(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "main.c")
	writeFile(t, filepath.Join(dir, "x"), "a")
	for _, s := range []string{`"y" limit(0)`, `"x" limit(-1)`, `"x" limit(1/0)`, `"x" limit(defined(X))`, `"x" limit(1) __limit__(1)`, `"x" prefix(])`, `"x" vendor::unsupported`, `"x" suffix(`, `unquoted`} {
		writeFile(t, src, "#embed "+s)
		if _, err := Process(src, nil, nil); err == nil || !strings.Contains(err.Error(), "main.c:1") {
			t.Errorf("%s: %v", s, err)
		}
	}
}
