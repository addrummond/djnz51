package mcs51

import (
	"reflect"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/place"
)

// The simulator starts with dirty internal and external RAM. Inspect each
// initialized byte and each omitted field before mutating either bit.
func TestAggregateStartup(t *testing.T) {
	const src = `
    struct Packet { unsigned char prefix; unsigned int count; unsigned char end; };
    union Sample { unsigned char low; unsigned long full; };
    volatile struct Packet packet = { .prefix=0x5a, .count=0xace1U };
    volatile union Sample reading = { .full=0x76543210UL };
    volatile unsigned char buffer[4] = { [1]=3, [3]=9 };
    volatile bool enabled = 256;
    volatile bool pending = false;
    volatile unsigned char command;
    volatile unsigned char sample;
    volatile unsigned char response;
    void main(){
        for(;;){
            if(command==3){for(;;){}}
            unsigned char op=sample;
            if(op==0)response=packet.prefix;
            else if(op==1)response=packet.count;
            else if(op==2)response=packet.count>>8;
            else if(op==3)response=packet.end;
            else if(op<8)response=buffer[op-4];
            else if(op<12)response=reading.full>>((op-8)<<3);
            else if(op==12)response=enabled+2*pending;
            else{
                pending=true;
                enabled=false;
                reading.low=op;
                response=reading.full;
            }
        }
    }`
	p, err := ir.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	for _, space := range []string{"DATA", "IDATA", "XDATA"} {
		t.Run(space, func(t *testing.T) {
			fixed := map[string]string{"packet": space, "reading": space, "buffer": space, "enabled": "BIT", "pending": "BIT"}
			out, err := compilePlaced(p, false, fixed)
			if err != nil {
				t.Fatal(err)
			}
			loc := out.Map.Locations
			base := loc["packet.prefix"]
			if base.Space.String() != space || loc["packet.count"].Address != base.Address+1 || loc["packet.end"].Address != base.Address+3 ||
				loc["reading.full"].Space.String() != space || loc["reading.full"] != loc["reading.low"] || loc["buffer"].Space.String() != space {
				t.Fatal(loc)
			}
			a, b := loc["enabled"], loc["pending"]
			if a.Space != place.BIT || b.Space != place.BIT || a == b || a.Address/8 != b.Address/8 {
				t.Fatal(a, b)
			}
			again, err := compilePlaced(p, false, fixed)
			if err != nil || !reflect.DeepEqual(again, out) {
				t.Fatalf("non-deterministic startup: %v", err)
			}
			runStorage(t, src, out,
				[]byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 0xee, 12, 8, 9, 10, 11},
				[]byte{0x5a, 0xe1, 0xac, 0, 0, 3, 0, 9, 0x10, 0x32, 0x54, 0x76, 1, 0xee, 2, 0xee, 0x32, 0x54, 0x76})
		})
	}
}

// Both arrays end at address 0xff in separate memory spaces. Startup must
// initialize the last byte of each without touching the first byte again.
func TestAggregateStartupBoundaries(t *testing.T) {
	const src = `
    [[djnz51::idata]] unsigned char upper[128]={[0]=1,[127]=2};
    [[djnz51::xdata]] unsigned char external[256]={[0]=4,[255]=8};
    volatile unsigned char command;
    volatile unsigned char sample;
    volatile unsigned char response;
    void main(){
      while(true){
         if(command==3){while(true){}}
         response=upper[sample&127]+external[sample];
      }
    }`
	out, err := Compile([]byte(src), true)
	if err != nil {
		t.Fatal(err)
	}
	m := out.Map
	if m.Locations["upper"].Space != place.IDATA || m.Locations["external"].Space != place.XDATA ||
		m.Placement.IndirectEnd != 256 || m.Placement.ExternalEnd != 256 {
		t.Fatal(m.Placement)
	}
	runStorage(t, src, out, []byte{0, 1, 126, 127, 128, 254, 255}, []byte{5, 0, 0, 2, 1, 0, 10})
}

func TestLocalAggregateFrames(t *testing.T) {
	const src = `
    typedef struct { unsigned char tag; unsigned int count; bool ready; } Record;
    typedef union { unsigned char low; unsigned int word; } Word;
    volatile unsigned char command;
    volatile unsigned char sample;
    volatile unsigned char response;
    unsigned char calculate(unsigned char n){
        volatile unsigned char bytes[5]={[1]=n,[4]=0x5a};
        Record r={.count=bytes[1]+0xffU,.ready=n};
        Word u={.word=r.count};
        unsigned char result=bytes[0]+bytes[2]+bytes[3]+bytes[4]+r.tag+r.ready;
        bytes[0]=255;
        bytes[2]=243;
        r.tag=99;
        u.low=0x31;
        return result+u.low+(u.word>>8);
    }
    void main(){
      for(;;){
        if(command==3){for(;;){}}
        response=calculate(sample);
      }
    }`
	p, err := ir.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	out, err := compileProgram(p, false)
	if err != nil {
		t.Fatal(err)
	}
	m := out.Map
	objs := p.Funcs[0].Objects
	if len(objs) != 3 {
		t.Fatal(objs)
	}
	base := m.FrameBase["calculate"]
	for k, offsets := range [][]int{{0}, {5, 6, 8}, {9, 9}} {
		for j, off := range offsets {
			loc := m.Locations[objs[k].Members[j]]
			if loc.Space != place.DATA || loc.Address != base+off {
				t.Fatalf("member %d.%d at %v, want DATA %d", k, j, loc, base+off)
			}
		}
	}
	if m.Frames["calculate"] < 12 || m.RAM+m.Stack > 128 {
		t.Fatal(m.Frames)
	}
	runStorage(t, src, out, []byte{0, 1, 255, 0, 2, 0}, []byte{139, 141, 141, 139, 141, 139})

	// A corrupt member offset must be rejected even within frame bounds.
	objects, _, err := storageObjects(p, nil)
	if err != nil {
		t.Fatal(err)
	}
	m.Locations[objs[2].Members[1]] = m.Locations[objs[1].Members[2]]
	if err := checkStorage(p, m, objects); err == nil || !strings.Contains(err.Error(), "unsafe member") {
		t.Fatal(err)
	}
}

func TestAggregateLocalOverflow(t *testing.T) {
	_, err := Compile([]byte("void main(){ volatile unsigned char buffer[257]; buffer[0]=1; }"), false)
	if err == nil || !strings.Contains(err.Error(), "do not fit") {
		t.Fatalf("accepted oversized array: %v", err)
	}
}
