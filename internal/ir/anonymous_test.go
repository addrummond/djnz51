package ir

import (
	"strings"
	"testing"
)

func TestAnonymousRecordLinkage(t *testing.T) {
	const shared = `
	struct Packet {
		union { unsigned x; unsigned char bytes[2]; } data;
		struct { unsigned char x; } pairs[2];
	};
	extern struct Packet packet;
	extern struct { unsigned char x; } flag;
	typedef struct { unsigned char x; } Count;
	unsigned read(Count count);
	`
	p, err := ParseUnits(append(pair(`
	struct Unrelated { unsigned long other; };
	`+shared+`
	unsigned result;
	void main(void) {
		Count count = { 2 };
		result = flag.x + packet.data.x + packet.pairs[1].x + read(count);
	}
	`, shared+`
	struct Packet packet = { .data.x=7, .pairs={{1},{3}} };
	unsigned read(Count count) { return count.x; }
	`), Unit{"third.c", []byte(`struct { unsigned char x; } flag={30};`)}))
	if err != nil {
		t.Fatal(err)
	}
	m := newMachine(p)
	if _, err := m.run("main"); err != nil || m.mem["result"] != 42 {
		t.Fatal(err, m.mem)
	}
}

func TestAnonymousRecordIdentity(t *testing.T) {
	for _, units := range [][]Unit{
		pair(`extern struct { char a; } value; void main(){}`, `struct { char b; } value;`),
		pair(`extern struct { struct {char x;} *p; } value; void main(){}`, `struct { struct {int x;} *p; } value;`),
		pair(`extern struct { char x; } value; struct { char x; } value; void main(){}`, ""),
		pair(`extern struct { char x; } value; void main(){}`, `struct Tag { char x; } value;`),
	} {
		if _, err := ParseUnits(units); err == nil || !strings.Contains(err.Error(), "conflicting") {
			t.Errorf("got %v for %v", err, units)
		}
	}
}

func TestAnonymousCallbackLinkage(t *testing.T) {
	const shared = `
	typedef struct { unsigned char (*read)(void); } Device;
	extern Device device;
	`
	p, err := ParseUnits(pair(`
	struct Pad { char x; };
	`+shared+`
	unsigned result;
	void main(void) { result=device.read(); }
	`, shared+`
	unsigned char get(void) { return 42; }
	Device device={get};
	`))
	if err != nil {
		t.Fatal(err)
	}
	m := newMachine(p)
	if _, err := m.run("main"); err != nil || m.mem["result"] != 42 {
		t.Fatal(err, m.mem)
	}
}
