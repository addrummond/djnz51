package mcs51

import (
	"bytes"
	"fmt"
	"testing"
)

// These expressions from FuzzPointerExpression exercise distinct compiler
// paths. Keep them independent of the generator and its byte encoding.
// Each read selects a[j].v[j]. Each write selects row i and increments i
// once. For these initializers, both the diagonal byte and the row tag
// have low bit j^1, so flip covers those indices as well as explicit XOR.
func TestPointerExpressionCorpus(t *testing.T) {
	cases := []struct {
		op         string
		flip       bool
		read, dest string
	}{
		{"+=", false, "a[j].v[j]", "(&a[i++])[0].v[j]"},
		{"+=", false, "a[j].v[j]", "p[i++].v[j]"},
		{"+=", false, "a[j].v[j]", "(j ? ((p + 1) - 1) : &((p + 1) - 1)[0])[i++].v[j]"},
		{"+=", false, "a[j].v[j]", "(&(j ? (j ? p : &p[0]) : &(j ? p : &p[0])[0])[0])[i++].v[j]"},
		{"+=", false, "a[j].v[j]", "(j)[(((*&(&(&*(((*pp) + 1) - 1))[1])[(i++) - 1]).v + 1) - 1)]"},
		{"+=", false, "(&a[j].v[0])[j]", "(*((&*(i++)[(((j ? (&a[0]) : &(&a[0])[0]) + 1) - 1)].v) + j))"},
		{"+=", false, "(&(&(_Generic(x, B: (j)[((a[j].v + 1) - 1)])))[0])[0]", "(*((&((p + 1) - 1)[0])[i++].v + j))"},
		{"+=", false, "(&(j ? a[j].v : &a[j].v[0])[1])[(j) - 1]", "(*&(*((j) + (_Generic(x, B: (&(&*(_Generic(x, B: (i++)[a])).v)[0]))))))"},
		{"+=", true, "a[j].v[j]", "(&(((j ? a : p)[i++].v + 1) - 1)[0])[(p[j].tag & 1)]"},
		{"+=", true, "(&0[&(j)[a[j].v]])[0]", "(&(*((&(*&0[&a[i++]]).v[0]) + (p[j].tag & 1))))[0]"},
		{"+=", true, "(&(&a[j].v[0])[0])[j]", "0[&0[&(*((&*(&*0[&a[i++]].v)) + (a[j].v[j] & 1)))]]"},
		{"+=", true, "(&(j)[a[j].v])[0]", "0[&(*((((&(&(&(*&(&(&*(*pp))[1])[(i++) - 1]))->v[0])[0]) + 1) - 1) + (j ^ 1)))]"},
		{"+=", true, "0[&0[&(*((&*(j ? a[j].v : &a[j].v[0])) + j))]]", "(*&(*(0[&0[&(*((&*(((*pp) + 1) - 1)) + i++))]].v + (j ^ 1))))"},
		{"+=", true, "(&(&(*&(*((j) + a[j].v))))[0])[0]", "0[&(&(&(&(&(&(*((&(j ? a : p)[0]) + i++)))[0])[0].v[0])[0])[0])[(p[j].tag & 1)]]"},
		{"+=", true, "(&(&(j ? a[j].v : &a[j].v[0])[0])[0])[j]", "(_Generic(x, B: (_Generic(x, B: (_Generic(x, B: (i++)[(&*p)].v[(p[j].tag & 1)]))))))"},
		{"+=", true, "(&0[&(j)[(&*(j ? a[j].v : &a[j].v[0]))]])[0]", "(*&(&(_Generic(x, B: (&(&(&*(((*pp) + 1) - 1))[1])[(i++) - 1])->v))[1])[((j ^ 1)) - 1])"},
		{"=", false, "(*((j) + a[j].v))", "(*(a + i++)).v[j]"},
		{"=", false, "(&(*((j) + (j ? a[j].v : &a[j].v[0]))))[0]", "(*&(&(*(a + i++)).v[0])[j])"},
		{"=", false, "(j)[a[j].v]", "(*&0[&(*&(&(&(&*(((*pp) + 1) - 1))[1])[(i++) - 1])[0].v[j])])"},
		{"=", false, "(j)[a[j].v]", "0[&0[&(*&(&(&(&*(((*pp) + 1) - 1))[1])[(i++) - 1])[0].v[j])]]"},
		{"=", false, "(&0[&(j)[a[j].v]])[0]", "(&(*((j) + (&*(&*(&(&(&(&(j ? a : p)[i++])[0])[0])->v[0]))))))[0]"},
		{"=", false, "(&0[&(*((j) + a[j].v))])[0]", "(*((&*(*&(_Generic(x, B: (i++)[(&*(j ? a : p))]))).v) + j))"},
		{"=", false, "(*((&*a[j].v) + j))", "(&(&(*&(*((&*(&(&(&(&(j ? a : p)[i++])[0])[0])->v[0])) + j))))[0])[0]"},
		{"=", false, "0[&(&a[j].v[1])[(j) - 1]]", "(*((&*(&*(((&(&(&(j ? a : p)[i++])[0])[0])->v + 1) - 1))) + j))"},
		{"=", false, "a[j].v[j]", "(*&0[&(j)[(j ? (&(*((((&*(&*(*pp))) + 1) - 1) + i++)))->v : &(&(*((((&*(&*(*pp))) + 1) - 1) + i++)))->v[0])]])"},
		{"=", true, "(_Generic(x, B: (*((j) + a[j].v))))", "p[i++].v[(p[j].tag & 1)]"},
		{"=", true, "(j)[(&(&*a[j].v)[0])]", "((a[j].v[j] & 1))[(&*(&*(_Generic(x, B: (*&(i++)[(j ? a : &a[0])]))).v))]"},
		{"=", true, "(((&a[j].v[0]) + 1) - 1)[j]", "(&(*(((j ^ 1)) + (((&*(&(*((((*pp) + 1) - 1) + i++)))->v) + 1) - 1))))[0]"},
		{"=", true, "(*&(&(_Generic(x, B: a[j].v))[1])[(j) - 1])", "(*&(&(_Generic(x, B: (&(*&(*((i++) + (&*(((*pp) + 1) - 1))))))->v))[1])[((j ^ 1)) - 1])"},
		{"^=", false, "0[&(*((j) + (&(&*a[j].v)[0])))]", "(j)[(*&0[&(*&(i++)[(_Generic(x, B: (&*(&(*pp)[0]))))])]).v]"},
		{"^=", false, "0[&(&0[&(&(((&*a[j].v) + 1) - 1)[0])[j]])[0]]", "0[&(&(*((j) + (i++)[(_Generic(x, B: (j ? a : p)))].v)))[0]]"},
		{"^=", false, "0[&(*((j) + (&(&*a[j].v)[0])))]", "(&(*((j) + (&(_Generic(x, B: (&(&*(((*pp) + 1) - 1))[1])[(i++) - 1])).v[0]))))[0]"},
		{"^=", true, "(&(&a[j].v[0])[0])[j]", "0[&0[&0[&(*((&*a) + i++)).v[(a[j].v[j] & 1)]]]]"},
		{"^=", true, "(*&(*((&*a[j].v) + j)))", "(*&(*((&*(&(*&(*((&*p) + i++))))->v) + (j ^ 1))))"},
		{"^=", true, "(j)[(j ? (&*a[j].v) : &(&*a[j].v)[0])]", "(*(((p[j].tag & 1)) + (&(j ? a : p)[i++])[0].v))"},
		{"^=", true, "(&0[&(*&(j)[a[j].v])])[0]", "0[&(*(((j ^ 1)) + (&(((&(*&(&(i++)[a])[0]))->v + 1) - 1)[0])))]"},
		{"^=", true, "0[&a[j].v[j]]", "0[&(&*(*&(_Generic(x, B: (&(&*(((*pp) + 1) - 1))[1])[(i++) - 1]))).v)[(j ^ 1)]]"},
		{"^=", true, "0[&(*((j) + (&(&*a[j].v)[0])))]", "(&(*(((p[j].tag & 1)) + (((_Generic(x, B: (&*(&(i++)[p])->v))) + 1) - 1))))[0]"},
		{"^=", true, "(&0[&(*&(j)[a[j].v])])[0]", "0[&(*(((j ^ 1)) + (&(((&(*&(&(i++)[(_Generic(x, B: (&*(*pp))))])[0]))->v + 1) - 1)[0])))]"},
		{"^=", true, "(j)[(j ? (j ? a[j].v : &a[j].v[0]) : &(j ? a[j].v : &a[j].v[0])[0])]", "(*(((p[j].tag & 1)) + (&(*&(j ? a : p)[i++]))->v))"},
		{"^=", true, "(&(_Generic(x, B: (&(&a[j].v[1])[(j) - 1])[0])))[0]", "(*&(_Generic(x, B: (*&(&(i++)[((a + 1) - 1)])->v[(p[j].tag & 1)]))))"},
	}
	for n, tc := range cases {
		t.Run(fmt.Sprintf("case_%02d", n), func(t *testing.T) {
			src := fmt.Sprintf(`
typedef unsigned char B;
typedef struct {B tag; B v[2];} S;
volatile B input,result[8];
void main(void){
 B x=input;
 S a[2]={{3,{11,24}},{8,{37,50}}};
 S *p=a;
 S **pp=&p;
 B i=x&1,j=(x>>1)&1;
 B y=%s;
 %s %s (B)(x+y);
 result[0]=i;result[1]=y;
 result[2]=a[0].tag;result[3]=a[0].v[0];result[4]=a[0].v[1];
 result[5]=a[1].tag;result[6]=a[1].v[0];result[7]=a[1].v[1];
}`, tc.read, tc.dest, tc.op)
			t.Log(src)
			m := buildTestImage(t, src)
			for input := range 256 {
				x := byte(input)
				i, j := x&1, (x>>1)&1
				col := j
				if tc.flip {
					col ^= 1
				}
				a := [2][2]byte{{11, 24}, {37, 50}}
				y := a[j][j]
				switch tc.op {
				case "=":
					a[i][col] = x + y
				case "+=":
					a[i][col] += x + y
				case "^=":
					a[i][col] ^= x + y
				default:
					t.Fatalf("unknown operator %q", tc.op)
				}
				want := []byte{i + 1, y, 3, a[0][0], a[0][1], 8, a[1][0], a[1][1]}
				m.start()
				m.write("input", uint64(x))
				m.until("@halt")
				if got := m.slot("result"); !bytes.Equal(got, want) {
					t.Fatalf("input %d: got %v want %v", x, got, want)
				}
			}
		})
	}
}
