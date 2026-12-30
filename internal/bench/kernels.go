package bench

import (
	"fmt"
	"math/rand/v2"
	"strings"

	"github.com/addrummond/djnz51/internal/sim"
)

// Probe genes are independently mutable. Shape selects a typed lvalue or
// control-flow template, Steps select operations within that template.
type Genes struct {
	Shape, Salt, Mask byte
	Steps             [6]byte
}

func genes(seed uint64) Genes {
	r := rand.New(rand.NewPCG(seed, 0x8051))
	g := Genes{Shape: byte(r.Uint32()), Salt: byte(r.Uint32()), Mask: byte(r.Uint32())}
	for i := range g.Steps {
		g.Steps[i] = byte(r.Uint32())
	}
	return g
}

const probeDriver = `volatile unsigned char command, sample, response;
unsigned char seen[6];
void probe(unsigned char x);
void main(void) {
    unsigned char op;
    for (;;) {
        op = command;
        if (op == 3) { for (;;) {} }
        if (op == 1) { probe(sample); response = seen[0]; }
        else response = seen[op - 4];
    }
}
`
const prelude = "typedef unsigned char B; typedef unsigned short W; extern B seen[6];\n"

type observation [6]byte
type kernel struct {
	source string
	eval   func(byte) observation
}

func (k kernel) trace(samples []byte) batch {
	var b batch
	for _, x := range samples {
		for i, y := range k.eval(x) {
			cmd := byte(i + 4)
			if i == 0 {
				cmd = 1
			}
			b.Commands = append(b.Commands, sim.Command{Command: cmd, Sample: x})
			b.Want = append(b.Want, y)
		}
	}
	b.Commands = append(b.Commands, sim.Command{Command: sim.Finish})
	return b
}

// Each statement sequences the update before the next read. Only unsigned
// fields are updated. The largest intermediate after promotion is 1022.
func aliasKernel(g Genes, alt bool) kernel {
	field, mask := "B v;", uint16(255)
	if g.Shape&1 != 0 {
		field = "unsigned v:9;"
		mask = 511
	}
	p, q := "p->v", "q->v"
	if alt {
		p, q = "(*p).v", "q[0].v"
	}
	var b strings.Builder
	fmt.Fprintf(&b, prelude+`typedef struct { %s B guard; } Cell;
static B bump(Cell *s, B n) { return s->v += n; }
void probe(B x) {
 Cell a[2]={{x,19},{%d,31}};
 Cell *p=&a[x&1], *q=&a[(x>>1)&1];
 B old=%s, r=%d;
`, field, g.Salt, p, g.Mask)
	for _, step := range g.Steps {
		switch step % 8 {
		case 1:
			fmt.Fprintf(&b, " r ^= %s++;\n", p)
		case 2:
			fmt.Fprintf(&b, " r = bump(q,r);\n")
		case 3:
			fmt.Fprintf(&b, " r += (x & %d) && %s++;\n", g.Mask, q)
		case 4:
			fmt.Fprintf(&b, " r ^= (x&4) ? (%s ^= r) : (%s += x);\n", q, p)
		case 5:
			fmt.Fprintf(&b, " r = (%s++, %s);\n", q, p)
		case 6:
			fmt.Fprintf(&b, " r += a[0].v ^ %s;\n", q)
		case 7:
			fmt.Fprintf(&b, " r = (%s += (signed char)((x&127)-64));\n", p)
		}
	}
	b.WriteString(` seen[0]=old; seen[1]=r; seen[2]=a[0].v; seen[3]=a[1].v;
 seen[4]=(a[0].v>>8) | ((a[1].v>>8)<<1);
 seen[5]=p->guard ^ q->guard;
}
`)
	return kernel{b.String(), func(x byte) observation {
		a := [2]uint16{uint16(x), uint16(g.Salt)}
		i, j := x&1, (x>>1)&1
		old, r := byte(a[i]), g.Mask
		for _, step := range g.Steps {
			switch step % 8 {
			case 1:
				r ^= byte(a[i])
				a[i] = (a[i] + 1) & mask
			case 2:
				a[j] = (a[j] + uint16(r)) & mask
				r = byte(a[j])
			case 3:
				if x&g.Mask != 0 {
					if a[j] != 0 {
						r++
					}
					a[j] = (a[j] + 1) & mask
				}
			case 4:
				if x&4 != 0 {
					a[j] ^= uint16(r)
					r ^= byte(a[j])
				} else {
					a[i] = (a[i] + uint16(x)) & mask
					r ^= byte(a[i])
				}
			case 5:
				a[j] = (a[j] + 1) & mask
				r = byte(a[i])
			case 6:
				r += byte(a[0] ^ a[j])
			case 7:
				a[i] = (a[i] + uint16(x&127) - 64) & mask
				r = byte(a[i])
			}
		}
		guard := byte(0)
		if i != j {
			guard = 19 ^ 31
		}
		return observation{old, r, byte(a[0]), byte(a[1]), byte(a[0]>>8 | a[1]>>8<<1), guard}
	}}
}

// The callback table is local so every input starts with the same targets.
// Only a selected row changes. Preserve the other row as an alias control.
func rowKernel(g Genes, alt bool) kernel {
	var b strings.Builder
	b.WriteString(prelude)
	fmt.Fprintf(&b, `typedef B (*Op)(B);
typedef struct { union { B v; B other; }; Op f; } Entry;
static B add(B v){ return v+%d; }
static B flip(B v){ return v^%d; }
void probe(B x){
 Entry rows[2][2]={ [0]={{.v=x,.f=add},{.v=%d,.f=flip}}, [1]={{.v=%d,.f=flip},{.v=%d,.f=add}} };
 B i=x&1, j=(x>>1)&1;
 Entry (*p)[2]=rows;
`, g.Salt, g.Mask, g.Steps[0], g.Steps[1], g.Steps[2])
	cell := "p[i][j]"
	if alt {
		cell = "*(*(p+i)+j)"
	}
	fmt.Fprintf(&b, " Entry *e=&(%s); Op *slot=&e->f; B r=e->f(e->v);\n", cell)
	for _, s := range g.Steps[3:] {
		switch s % 5 {
		case 1:
			b.WriteString(" *slot=flip;\n")
		case 2:
			b.WriteString(" *slot=add;\n")
		case 3:
			b.WriteString(" e->v+=r;\n")
		case 4:
			b.WriteString(" r^=rows[j][i].f(e->v);\n")
		}
	}
	call := "p[i][j].f(e->v)"
	if alt {
		call = "(*slot)(e->v)"
	}
	fmt.Fprintf(&b, ` seen[0]=r; seen[1]=%s;
 seen[2]=rows[0][0].v; seen[3]=rows[0][1].v;
 seen[4]=rows[1][0].v; seen[5]=rows[1][1].v;
}
`, call)
	return kernel{b.String(), func(x byte) observation {
		v := [4]byte{x, g.Steps[0], g.Steps[1], g.Steps[2]}
		flip := [4]bool{false, true, true, false}
		i, j := x&1, x>>1&1
		n := 2*i + j
		call := func(idx byte) byte {
			if flip[idx] {
				return v[n] ^ g.Mask
			}
			return v[n] + g.Salt
		}
		r := call(n)
		for _, s := range g.Steps[3:] {
			switch s % 5 {
			case 1:
				flip[n] = true
			case 2:
				flip[n] = false
			case 3:
				v[n] += r
			case 4:
				r ^= call(2*j + i)
			}
		}
		return observation{r, call(n), v[0], v[1], v[2], v[3]}
	}}
}

// All arithmetic in the recurrence is unsigned. Explicit word truncation
// also makes the kernel portable to hosts with 32-bit int.
func liveKernel(g Genes, alt bool) kernel {
	var b strings.Builder
	fmt.Fprintf(&b, prelude+`static W fold(W a,W b){return (W)((a ^ b) + %du);}
void probe(B x){
 W a=(W)(x*257u), b=(W)(a^%du), c=fold(b,x), d=fold(a,c);
 B i=0;
`, g.Salt, g.Mask)
	if alt {
		b.WriteString(" while(i<3){\n")
	} else {
		b.WriteString(" for(;i<3;i++){\n")
	}
	for _, s := range g.Steps {
		switch s % 8 {
		case 1:
			b.WriteString(" a+=fold(b,c);\n")
		case 2:
			b.WriteString(" b=(W)((unsigned)c<<3) ^ d;\n")
		case 3:
			b.WriteString(" c^=fold(a,d);\n")
		case 4:
			b.WriteString(" d+=b/(a|1u);\n")
		case 5:
			b.WriteString(" a^=c%(b|1u);\n")
		case 6:
			b.WriteString(" if(b<c) d-=a; else a+=d;\n")
		case 7:
			b.WriteString(" switch((x+i)&3){case 0: c++; case 1: b+=c; break; default: d^=b;}\n")
		}
	}
	if alt {
		b.WriteString(" i++;\n")
	}
	b.WriteString(` }
 c^=d;
 seen[0]=a; seen[1]=a>>8; seen[2]=b; seen[3]=b>>8; seen[4]=c; seen[5]=c>>8;
}
`)
	return kernel{b.String(), func(x byte) observation {
		fold := func(a, b uint16) uint16 { return (a ^ b) + uint16(g.Salt) }
		a := uint16(x) * 257
		b := a ^ uint16(g.Mask)
		c := fold(b, uint16(x))
		d := fold(a, c)
		for i := range byte(3) {
			for _, s := range g.Steps {
				switch s % 8 {
				case 1:
					a += fold(b, c)
				case 2:
					b = c<<3 ^ d
				case 3:
					c ^= fold(a, d)
				case 4:
					d += b / (a | 1)
				case 5:
					a ^= c % (b | 1)
				case 6:
					if b < c {
						d -= a
					} else {
						a += d
					}
				case 7:
					switch (x + i) & 3 {
					case 0:
						c++
						fallthrough
					case 1:
						b += c
					default:
						d ^= b
					}
				}
			}
		}
		c ^= d
		return observation{byte(a), byte(a >> 8), byte(b), byte(b >> 8), byte(c), byte(c >> 8)}
	}}
}

// Read through both sides of a page boundary. Only the first row has a
// string initializer, so element 256 and the tail must be zero-filled.
func tableKernel(g Genes, alt bool) kernel {
	var b strings.Builder
	b.WriteString(prelude)
	var data [2][260]byte
	for i := range 255 {
		data[0][i] = byte(i)*g.Salt + g.Mask
	}
	data[0][255] = g.Shape
	row := g.Steps[0] & 1
	n := int(g.Steps[1]%6) + 254
	data[1][n] = g.Steps[2]
	data[1][255] = g.Steps[3]
	data[1][257] = 0 // The final designator overrides any earlier write.
	local := g.Shape&1 != 0
	if local {
		b.WriteString("void probe(B x){\n")
	} else if g.Shape&2 != 0 {
		b.WriteString("const ")
	}
	b.WriteString("B a[][260]={")
	if alt {
		b.WriteString("{")
	}
	b.WriteString("\"")
	for _, v := range data[0][:256] {
		fmt.Fprintf(&b, "\\%03o", v)
	}
	b.WriteString("\"")
	if alt {
		b.WriteString("}")
	}
	fmt.Fprintf(&b, ", [1][%d]=%d,[1][255]=%d,[1][257]=0};\n", n, g.Steps[2], g.Steps[3])
	if !local {
		b.WriteString("void probe(B x){\n")
	}
	fmt.Fprintf(&b, " const B *p=&a[%d][254]; W i=x;\n", row)
	if alt {
		b.WriteString(" seen[0]=i[a[0]]; seen[1]=*(*(a+1)+i);\n")
	} else {
		b.WriteString(" seen[0]=a[0][i]; seen[1]=a[1][i];\n")
	}
	b.WriteString(` seen[2]=*p++; seen[3]=*p++; seen[4]=*p;
 seen[5]=a[1][256+(i&3)] ^ (sizeof a / sizeof a[0]);
}
`)
	return kernel{b.String(), func(x byte) observation {
		return observation{data[0][x], data[1][x], data[row][254], data[row][255], data[row][256], data[1][256+int(x&3)] ^ 2}
	}}
}
