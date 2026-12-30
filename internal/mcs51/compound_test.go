package mcs51

import "testing"

func TestCompoundLiteralLifetime(t *testing.T) {
	const src = `
 typedef unsigned char byte;
 struct Pair { byte lo; unsigned int hi; };
 volatile byte command, sample, response;
 byte add(byte *row) { return row[0] + row[1]; }
 void main(void) {
   while (1) {
     if (command == 3) { while (1) {} }
     byte x = sample;
     byte *p = (byte[]){x, x+1};
     byte *q = &(byte){x ^ 0x55};
     byte value = add((byte[][2]){{x, 2}, {x, 7}}[x & 1]);
     p[1] += *q;
     response = p[1] + ((struct Pair){.hi = value + 256U}).hi;
   }
 }
 `
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	inputs := []byte{0, 1, 2, 127, 128, 254, 255, 1, 0}
	var want []byte
	for _, x := range inputs {
		k := byte(2)
		if x&1 != 0 {
			k = 7
		}
		want = append(want, x+1+(x^0x55)+x+k)
	}
	runStorage(t, src, out, inputs, want)
}

func TestStaticCompoundLiteralPointers(t *testing.T) {
	const src = `
 struct Item { int value; };
 struct Box { struct Item *item; int *other; };
 struct Item item = {7};
 struct Box *box = &(struct Box){ &item, 0 };
 struct Box *named = & (struct Box){ .item = 0, .other = &item.value };
 volatile unsigned char command, sample, response;
 void main(void) {
   while (1) {
     if (command == 3) while (1) {}
     *named->other = sample;
     response = box->other || named->item ? 0 : box->item->value;
   }
 }`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	inputs := []byte{0, 1, 127, 255}
	runStorage(t, src, out, inputs, inputs)
}
