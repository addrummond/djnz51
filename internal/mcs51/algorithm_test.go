package mcs51

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Each seed starts at reset. The host and target expose node indices and
// individual bytes so that pointer encodings and record padding stay private.
func algorithmImages(t *testing.T, body string, size int, want []byte) {
	t.Helper()
	if len(want) != 256*size {
		t.Fatalf("reference produced %d bytes, want %d", len(want), 256*size)
	}
	for _, device := range []string{"efm8lb12f32e", "efm8lb12f64e"} {
		t.Run(device, func(t *testing.T) {
			m := deviceMachine(t, device, body+"\nvoid main(void){probe();}\n")
			for seed := range 256 {
				m.start()
				m.write("seed", uint64(seed))
				m.until("@halt")
				got := m.slot("result")
				expected := want[seed*size : (seed+1)*size]
				if !bytes.Equal(got, expected) {
					t.Fatalf("seed %d got % x, want % x", seed, got, expected)
				}
			}
		})
	}
}

func TestRecordPointerAliasing(t *testing.T) {
	const src = `
 typedef unsigned char U;
 volatile U seed, result[6];
 typedef struct Node Node;
 struct Node { Node *next; U key; };
 struct Queue { Node *head, **tail; };
 struct Queue q = {0, &q.head};
 Node nodes[4];
 void append(struct Queue *queue, Node *p) {
     p->next = 0;
     *queue->tail = p;
     queue->tail = &p->next;
 }
 void pop(Node **slot) { *slot = (*slot)->next; }
 U traverse(Node *p, U count) {
     while (count--) pop(&p);
     U key = p->key;
     p = 0;
     return p ? 255 : key;
 }
 U step(const Node *p) {
     ++p;
     p += 1;
     return p->key;
 }
 void probe(void) {
     U i;
     for (i=0; i<4; ++i) {
         nodes[i].key = seed + i;
         append(&q, nodes+i);
     }
     result[0] = traverse(q.head, seed&3);
     result[1] = q.head->key;
     result[2] = step(nodes);
     result[3] = *q.tail == 0;
     pop(&q.head);
     result[4] = q.head->key;
     result[5] = q.tail == &nodes[3].next;
 }`
	var want []byte
	for seed := range 256 {
		x := byte(seed)
		want = append(want, x+(x&3), x, x+2, 1, x+1, 1)
	}
	algorithmImages(t, src, 6, want)
}

// The optional corpus uses locally downloaded, hash-checked sources. See
// docs/development/testing.md for the download command and portability limits.
func TestClangAlgorithms(t *testing.T) {
	dir := os.Getenv("DJNZ51_ALGORITHMS")
	if dir == "" {
		t.Skip("set DJNZ51_ALGORITHMS to the source directory")
	}
	manifest, err := os.ReadFile("testdata/algorithms.txt")
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]string{}
	for line := range strings.Lines(string(manifest)) {
		fields := strings.Fields(line)
		name := fields[0]
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if fmt.Sprintf("%x", sha256.Sum256(b)) != fields[1] {
			t.Fatalf("unexpected contents for %s", name)
		}
		files[name] = strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
	}
	excerpt := func(name string, first, last int) string {
		return strings.Join(files[name+".txt"][first-1:last], "\n") + "\n"
	}
	run := func(name string, size int, code string) {
		t.Run(name, func(t *testing.T) {
			src := fmt.Sprintf("typedef unsigned char U;\nvolatile U seed,result[%d];\n#define NULL 0\n", size) + code
			host := src + `
extern int putchar(int);
int main(void) {
    for (int i=0; i<256; i++) {
        seed=i;
        probe();
        for (int j=0; j<sizeof result; j++) putchar(result[j]);
    }
    return 0;
}`
			exe := filepath.Join(t.TempDir(), "reference")
			cmd := exec.Command("clang", "-std=c11", "-funsigned-char", "-O2", "-x", "c", "-", "-o", exe)
			cmd.Stdin = strings.NewReader(host)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("clang: %v\n%s", err, out)
			}
			want, err := exec.Command(exe).Output()
			if err != nil {
				t.Fatal(err)
			}
			algorithmImages(t, src, size, want)
		})
	}
	run("list", 23, excerpt("list", 3, 160)+`
element nodes[11];
void probe(void) {
  U i, x = seed, c = x & 1, d = x & 2;
  element *p;
  for (i = 0; i < 11; i++) {
    x = x * 29 + 17;
    nodes[i].i = (x >> 4) - 8;
    nodes[i].next = i == 10 ? (c ? nodes : NULL) : nodes + i + 1;
    nodes[i].prev = NULL;
  }
  p = listsort(nodes, c, d);
  for (i = 0; i < 11; i++) {
    result[i] = p - nodes;
    result[i + 11] = p->prev ? p->prev - nodes : 255;
    p = p->next;
  }
  result[22] = p ? p - nodes : 255;
}
`)
	run("queue", 24, excerpt("queue", 407, 535)+`
#define _Q_INVALIDATE(x)
TAILQ_HEAD(head, item);
struct item {
  TAILQ_ENTRY(item) link;
};
struct head a, b;
struct item v[12];
void probe(void) {
  U i, x = seed;
  struct item *p;
  TAILQ_INIT(&a);
  TAILQ_INIT(&b);
  for (i = 0; i < 11; i++) {
    p = &v[i];
    if (x & 1) {
      TAILQ_INSERT_HEAD(&a, p, link);
    } else {
      TAILQ_INSERT_TAIL(&b, p, link);
    }
    x = x * 29 + 13 + (x >> 5);
  }
  TAILQ_CONCAT(&a, &b, link);
  p = v + seed % 11;
  TAILQ_REPLACE(&a, p, &v[11], link);
  for (i = 0; i < 7; i++) {
    p = v + ((seed + i + 1) % 11);
    TAILQ_REMOVE(&a, p, link);
    if (x & 1) {
      TAILQ_INSERT_TAIL(&a, p, link);
    } else {
      TAILQ_INSERT_HEAD(&a, p, link);
    }
    x = x * 29 + 13 + (x >> 5);
  }
  p = a.tqh_first;
  for (i = 0; i < 11; i++) {
    result[i] = p - v;
    result[11 + i] = *p->link.tqe_prev == p;
    p = p->link.tqe_next;
  }
  result[22] = p == NULL;
  result[23] = *a.tqh_last == NULL;
}
`)
	run("tree", 31, excerpt("tree", 59, 113)+strings.TrimSuffix(strings.TrimSpace(excerpt("tree", 158, 237)), "\\")+"\n"+`
SPLAY_HEAD(head, item);
struct item {
  SPLAY_ENTRY(item) link;
  U key;
};
struct head a;
struct item v[13];
int compare(struct item *p, struct item *q) { return p->key - q->key; }
void head_SPLAY(struct head *, struct item *);
SPLAY_GENERATE(head, item, link, compare)
void probe(void) {
  U i, x = seed;
  struct item *p;
  SPLAY_INIT(&a);
  for (i = 0; i < 13; i++) {
    v[i].key = x;
    x = x * 29 + 17;
    head_SPLAY_INSERT(&a, v + i);
  }
  for (i = 0; i < 4; i++) {
    p = v + (seed + i * 3) % 13;
    result[i] = head_SPLAY_REMOVE(&a, p) == p;
  }
  head_SPLAY(&a, v + seed % 13);
  result[4] = a.sph_root - v;
  for (i = 0; i < 13; i++) {
    p = v[i].link.spe_left;
    result[5 + i] = p ? p - v : 255;
    p = v[i].link.spe_right;
    result[18 + i] = p ? p - v : 255;
  }
}
`)
	run("circle", 27, excerpt("utlist", 96, 103)+excerpt("utlist", 237, 311)+excerpt("utlist", 941, 973)+excerpt("utlist", 1026, 1038)+`
#define LDECLTYPE(x) struct item *
struct item {
  struct item *next, *prev;
  U key;
};
struct item v[13];
int compare(struct item *p, struct item *q) { return p->key - q->key; }
void probe(void) {
  U i, x = seed;
  struct item *p, *h = NULL;
  for (i = 0; i < 13; i++) {
    p = v + i;
    p->key = x >> 5;
    if (x & 8) {
      CDL_APPEND(h, p);
    } else {
      CDL_PREPEND(h, p);
    }
    x = x * 29 + 17;
  }
  for (i = 0; i < 5; i++) {
    p = v + (seed + i * 3) % 13;
    CDL_DELETE(h, p);
    CDL_APPEND(h, p);
  }
  CDL_SORT(h, compare);
  p = h;
  for (i = 0; i < 13; i++) {
    result[i] = p - v;
    result[13 + i] = p->prev - v;
    p = p->next;
  }
  result[26] = p == h;
}
`)
	run("puff", 34, `
#define NIL 0
struct state { U *out; unsigned long outcnt, outlen; } st;
U v[32];
int copy(struct state *s, int len, unsigned dist) {
`+excerpt("puff", 489, 504)+`
  return 0;
}
void probe(void) {
  U i, x = seed;
  for (i=0; i<32; i++) {
    x = x*29+17;
    v[i] = x;
  }
  st.out = v;
  st.outcnt = 8;
  st.outlen = 32;
  result[32] = copy(&st, 1+(seed>>3), 1+(seed&7));
  result[33] = st.outcnt;
  for (i=0; i<32; i++) result[i] = v[i];
}
`)

	// Instantiate only the integer routines from the klib macro. Emit both
	// bytes even on the host, where int can be wider.
	for _, a := range []struct {
		name        string
		first, last int
		call        string
	}{
		{"heap", 125, 149, "ks_heapmake_x(19,v); ks_heapsort_x(19,v);"},
		{"insert", 150, 157, "__ks_insertsort_x(v,v+19);"},
		{"select", 233, 259, "chosen = ks_ksmall_x(19,v,seed%19);"},
	} {
		code := strings.NewReplacer("\\", "", "##name", "x").Replace(excerpt("sort", a.first, a.last))
		for _, typ := range []string{"U", "int"} {
			run(a.name+"_"+typ, 40, "#define type_t "+typ+"\n"+excerpt("sort", 74, 74)+`
typedef unsigned int size_t;
#define __sort_lt(a,b) ((a)<(b))
`+code+`
type_t v[19];
void probe(void) {
  U i, x = seed;
  type_t chosen = 0;
  for (i=0; i<19; i++) {
    x = x*29+17;
    v[i] = ((x>>2)-32)*257;
  }
  `+a.call+`
  for (i=0; i<19; i++) {
    result[i] = v[i];
    result[19+i] = (unsigned int)v[i] >> 8;
  }
  result[38] = chosen;
  result[39] = (unsigned int)chosen >> 8;
}
`)
		}
	}
}
