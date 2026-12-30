package mcs51

import "testing"

// Change either the data byte or the pointer itself after the first store.
// Volatile must survive every array, record and pointer conversion on the path.
func TestQualifiedMemoryReload(t *testing.T) {
	const common = `
 typedef unsigned char U;
 volatile U first, second;
 volatile U cell, other;
 volatile U *volatile slot;
 volatile U *volatile replacement;
 `
	for _, tc := range []struct {
		name, decl, init, read string
		redirect               bool
	}{
		{"matrix of slots", `
 struct Matrix { volatile U *volatile *grid[2][3]; } m;
 `, "m.grid[1][2]=&slot;", "**m.grid[1][2]", true},
		{"row pointer field", `
 typedef volatile U *volatile Slot;
 Slot rows[2][3];
 struct View { Slot (*matrix)[3]; } view;
 `, "view.matrix=rows; rows[1][2]=&cell;", "*view.matrix[1][2]", false},
		{"qualified conditional", `
 volatile U *const volatile *left;
 volatile U *volatile *right;
 volatile U choice;
 `, "left=&replacement; right=&slot; choice=0;", "**(choice ? left : right)", true},
		{"record array", `
 struct Inner { const U tag; const volatile U *data[2]; };
 struct Outer { struct Inner a[2]; } outer;
 `, "outer.a[1].data[1]=&cell;", "*outer.a[1].data[1]", false},
		{"nested const aggregate", `
 struct Box { volatile U *volatile *p; };
 struct Wrap { struct Box box[2]; } w;
 const volatile struct Wrap *view;
 `, "w.box[1].p=&slot;view=&w;", "**view->box[1].p", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := common + tc.decl + `
   void main(void) {
    cell=17; other=93; slot=&cell; replacement=&other;
    ` + tc.init + `
    first=` + tc.read + `;
    second=` + tc.read + `;
   }`
			for _, name := range []string{"efm8lb12f32e", "efm8lb12f64e"} {
				t.Run(name, func(t *testing.T) {
					m := deviceMachine(t, name, src)
					m.start()
					for range 5000 {
						if m.read("first") == 17 {
							if tc.redirect {
								m.write("slot", m.read("replacement"))
							} else {
								m.write("cell", 93)
							}
							m.until("@halt")
							if got := m.read("second"); got != 93 {
								t.Fatalf("second read got %d, want 93\n%s", got, src)
							}
							return
						}
						if err := m.cpu.Step(); err != nil {
							t.Fatal(err)
						}
					}
					t.Fatalf("first read got %d, want 17\n%s", m.read("first"), src)
				})
			}
		})
	}
}
