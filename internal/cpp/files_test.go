package cpp

import (
	"bytes"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestParallelFiles(t *testing.T) {
	t.Setenv("SOURCE_DATE_EPOCH", "123456")
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "shared.h"), "#if 0\nunused\n#endif\n#define SAME 42\n")
	var paths []string
	for i := range 9 {
		path := filepath.Join(dir, fmt.Sprintf("%d.c", i))
		paths = append(paths, path)
		writeFile(t, path, fmt.Sprintf(`#include "shared.h"
#warning message %d
#define VALUE%d 3
#line 10 "common.c"
int x = VALUE%d + SAME;
const char *t=__TIME__;
`, i, i, i))
	}
	var expected Sources
	skipped := map[string][]int{}
	var log bytes.Buffer
	var want [][]byte
	for _, path := range paths {
		b, err := processUnit(path, nil, nil, nil, &expected, skipped, time.Now(), &log)
		if err != nil {
			t.Fatal(err)
		}
		want = append(want, b)
	}
	for _, n := range []int{1, 2, 8} {
		var got Sources
		lines := map[string][]int{}
		var warnings bytes.Buffer
		data, err := processFiles(paths, nil, nil, &got, lines, &warnings, n)
		if err != nil || !reflect.DeepEqual(data, want) || !reflect.DeepEqual(got, expected) || !reflect.DeepEqual(skipped, lines) || warnings.String() != log.String() {
			t.Fatalf("%d workers differ from sequential preprocessing: %v", n, err)
		}
	}
	var warnings bytes.Buffer
	_, err := processFiles([]string{paths[0], filepath.Join(dir, "bad.c"), paths[1]}, nil, nil, nil, nil, &warnings, 3)
	if err == nil || !strings.Contains(warnings.String(), "message 0") || strings.Contains(warnings.String(), "message 1") {
		t.Fatal(err, warnings.String())
	}
}
