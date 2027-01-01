package ir

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestOperationEncoding(t *testing.T) {
	for i, name := range operationNames {
		if i == 0 {
			continue
		}
		b, err := json.Marshal(Operation(i))
		var got Operation
		if name == "" || err != nil || string(b) != "\""+name+"\"" || json.Unmarshal(b, &got) != nil || int(got) != i {
			t.Fatalf("operation %d, encoded %s, decoded %v: %v", i, b, got, err)
		}
	}
	var op Operation
	if json.Unmarshal([]byte(`"unknown"`), &op) == nil {
		t.Fatal("accepted unknown operation")
	}
}

func TestInternLinkedNames(t *testing.T) {
	const name = "result"
	p := Program{Globals: []Global{{Name: strings.Clone(name)}}, Funcs: []Func{{Name: "main", Code: []Inst{
		{Op: OpStore, Name: strings.Clone(name)},
		{Op: OpLoad, Name: strings.Clone(name)},
		{Op: OpCall, Name: strings.Clone("main"), Bases: []string{strings.Clone(name)}},
	}}}}
	p.internNames()
	f := p.Funcs[0]
	same := func(a, b string) bool { return a == b && reflect.ValueOf(a).Pointer() == reflect.ValueOf(b).Pointer() }
	if !same(f.Name, f.Code[2].Name) || !same(p.Globals[0].Name, f.Code[0].Name) || !same(f.Code[1].Name, f.Code[0].Name) || !same(f.Code[2].Bases[0], p.Globals[0].Name) {
		t.Fatal("linked references do not share their canonical spelling")
	}
}

func TestInstructionPayloadEncoding(t *testing.T) {
	for _, tc := range []struct{ key, value string }{
		{"Trap", `"halt"`},
		{"AssertionMessage", `"must be constant"`},
		{"Label", `{"Schema":"settings","Field":"mode"}`},
		{"Assembly", `{"Scratch":2}`},
	} {
		var i Inst
		if err := json.Unmarshal([]byte(`{"Op":"jmp","`+tc.key+`":`+tc.value+`}`), &i); err != nil {
			t.Fatal(err)
		}
		if i.InstExtra == nil {
			t.Fatalf("missing %s", tc.key)
		}
		b, err := json.Marshal(i)
		var got Inst
		if err != nil || !strings.Contains(string(b), `"`+tc.key+`":`) || json.Unmarshal(b, &got) != nil || !reflect.DeepEqual(i, got) {
			t.Fatalf("%s round trip: %s, %v", tc.key, b, err)
		}
	}
	var zero Inst
	if zero.Trap() != "" || zero.AssertionMessage() != "" || zero.Label() != nil || zero.Assembly() != nil {
		t.Fatal("ordinary instructions must have empty payloads")
	}
}
