package ir

import "testing"

func TestWideRAMArrayIndexes(t *testing.T) {
	p := mustParseIR(t, `
unsigned char small[8];
unsigned char bytes[600];
unsigned words[400];
volatile unsigned index;
unsigned result;
void main(void) {
    small[index & 7] = 1;
    bytes[255] = 2;
    bytes[index++] = 4;
    words[index] = 0x1200;
    result = words[index] + bytes[255] + bytes[index - 1] + small[0];
}
`)
	marked := map[string]int{}
	for _, i := range p.Funcs[0].Code {
		if (i.Op == OpALoad || i.Op == OpAStore) && i.WideIndex {
			marked[i.Name]++
		}
	}
	if marked["bytes"] != 4 || marked["words"] != 2 || marked["small"] != 0 {
		t.Fatalf("wide accesses = %v", marked)
	}
	m := newMachine(p)
	m.mem["index"] = 256
	if _, err := m.run("main"); err != nil || m.mem["index"] != 257 || m.mem["result"] != 0x1207 {
		t.Fatal(err, m.mem)
	}
}

func TestLargeAggregateMembers(t *testing.T) {
	p := mustParseIR(t, `
struct Box { unsigned char prefix[300]; unsigned suffix; unsigned char rows[2][300]; };
union State { unsigned char bytes[400]; struct { unsigned char pad[350]; unsigned word; } fields; };
static_assert(sizeof(struct Box) == 902);
static_assert(__djnz51_offsetof(struct Box, suffix) == 300);
static_assert(sizeof(union State) == 400);
static_assert(__djnz51_offsetof(union State, fields.word) == 350);
struct Box box = { .suffix = 3, .rows[1][299] = 5 };
union State state = { .fields.word = 0x1234 };
volatile unsigned index;
unsigned result;
void main(void) {
    box.rows[0][index++] = 7;
    box.suffix += box.rows[1][index];
    result = box.suffix + box.rows[0][index - 1] + state.bytes[index + 51];
}
`)
	m := newMachine(p)
	m.mem["index"] = 298
	if _, err := m.run("main"); err != nil || m.mem["index"] != 299 || m.mem["result"] != 0x43 {
		t.Fatal(err, m.mem)
	}
}

func TestWideAddressesAcrossUnits(t *testing.T) {
	p, err := ParseUnits(pair(`
extern unsigned array[];
[[djnz51::xdata]] extern const unsigned char pinned[];
unsigned *start = &array[300];
unsigned grid[2][300];
volatile unsigned index;
unsigned result;
void main(void) {
    unsigned *p = &grid[1][index];
    *p = pinned[index];
    result = grid[1][index] + *start + array[index];
}
`, `
unsigned array[400] = { [300] = 10, [299] = 20 };
const unsigned char pinned[400] = { [299] = 30 };
`))
	if err != nil {
		t.Fatal(err)
	}
	m := newMachine(p)
	m.mem["index"] = 299
	if _, err := m.run("main"); err != nil || m.mem["result"] != 60 {
		t.Fatal(err, m.mem)
	}
}

func TestWideAutomaticRows(t *testing.T) {
	p := mustParseIR(t, `
typedef unsigned char Row[300];
unsigned result;
void write(unsigned char rows[][300], unsigned index) {
    rows[1][index] = 37;
}
void main(void) {
    Row rows[2];
    Row (*p)[2] = &rows;
    static_assert(sizeof(rows) == 600);
    write(*p, 299);
    result = rows[1][299];
}
`)
	m := newMachine(p)
	if _, err := m.run("main"); err != nil || m.mem["result"] != 37 {
		t.Fatal(err, m.mem)
	}
}
