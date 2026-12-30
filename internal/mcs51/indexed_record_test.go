package mcs51

import (
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
)

func TestIndexedRecordPlacement(t *testing.T) {
	const src = `
 typedef struct {unsigned char kind; unsigned __int24 value; signed int step; unsigned mode:3, level:5;} Entry;
 Entry entries[2]={{1,0xffffUL,-3,7,19},{2,0xffffffUL,12,2,4}};
 unsigned int grid[2][2]={{1,256},{65535U,3}};
 volatile unsigned char command,sample,response;
 void main(){
   while(1){
     if(command==3){while(1){}}
     unsigned char row=sample&1, col=(sample>>1)&1;
     entries[row].value+=grid[row][col]++;
     entries[row].mode++;
     response=(entries[row].value>>16)+entries[row].mode+entries[row].level+entries[row].step+entries[row].kind;
   }
 }`
	prog, err := ir.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	inputs := []byte{0, 1, 2, 3, 1, 1, 0, 3, 2, 0, 2, 2, 2, 1, 3}
	value := [2]uint32{65535, 0xffffff}
	mode := [2]byte{7, 2}
	grid := [2][2]uint16{{1, 256}, {65535, 3}}
	var want []byte
	for _, x := range inputs {
		i, j := x&1, x>>1
		value[i] = (value[i] + uint32(grid[i][j])) & 0xffffff
		grid[i][j]++
		mode[i] = (mode[i] + 1) & 7
		want = append(want, byte(value[i]>>16)+mode[i]+[2]byte{17, 18}[i])
	}
	for _, space := range []string{"DATA", "IDATA", "XDATA"} {
		t.Run(space, func(t *testing.T) {
			out, err := compilePlaced(prog, false, map[string]string{"grid": space, "entries": space})
			if err != nil {
				t.Fatal(err)
			}
			runStorage(t, src, out, inputs, want)
		})
	}
}

func TestRecordAccessCost(t *testing.T) {
	prog, err := ir.Parse([]byte(`
 struct S{unsigned char id;unsigned long count;};
 volatile struct S a[3];
 volatile unsigned char i;
 void main(void){a[i].count++; a[i].id=0;}
 `))
	if err != nil {
		t.Fatal(err)
	}
	objects, _, err := storageObjects(prog, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range objects {
		if o.Name == "a" {
			if o.Accesses != 9 || o.Size != 15 {
				t.Fatal(o)
			}
			return
		}
	}
	t.Fatal(objects)
}
