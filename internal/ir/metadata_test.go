package ir

import (
	"strings"
	"testing"
)

func TestMetadataValidation(t *testing.T) {
	for _, tc := range []struct{ body, want string }{
		{`__djnz51_metadata("s",0,1,"a",x++);`, "side-effect-free"},
		{`__djnz51_metadata("s",0,1,"a",1.5);`, "integer"},
		{`__djnz51_metadata("s",0,1,"a",&x);`, "integer"},
		{`__djnz51_metadata("s",0,1,"a",v);`, "metadata"},
		{`__djnz51_metadata("s",0,1,"a",x);`, "unresolved"},
		{`__djnz51_metadata("s",0,1,"a",1); __djnz51_metadata("s",0,1,"a",2);`, "first published"},
		{`__djnz51_metadata("",0,1,"a",1);`, "nonempty"},
		{`if(0)__djnz51_metadata("s",0,1,"a",x);`, ""},
	} {
		p, err := Parse([]byte("int x;volatile int v;void main(void){" + tc.body + "}"))
		if err == nil {
			p, err = p.Evaluate()
		}
		if tc.want == "" {
			if err != nil || len(p.Metadata) != 0 {
				t.Errorf("%s: %v", tc.body, err)
			}
		} else if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v", tc.body, err)
		}
	}
}

func TestMetadataPublication(t *testing.T) {
	p := mustParseIR(t, `static void publish(int group) {
 for(unsigned char i=0;i<3;i++) __djnz51_metadata("demo.v1",group,i,"test",i-1);
 }
 void main(void){
 publish(2);
 publish(2);
 publish(3);
 }`)
	q, err := p.Evaluate()
	if err != nil {
		t.Fatal(err)
	}
	if len(q.Metadata) != 6 || q.Metadata[0].Value != "-1" || !q.Metadata[0].Signed || q.Metadata[0].Width != 16 || len(q.Metadata[0].Sources) != 3 || q.Metadata[3].Group != "3" {
		t.Fatal(q.Metadata)
	}
	if len(p.Metadata) != 0 {
		t.Fatal("modified input")
	}
}

func TestMetadataRollback(t *testing.T) {
	p := mustParseIR(t, `volatile unsigned v;
 static void emit(int x){
 __djnz51_metadata("s",1,2,"v",x);
 v=x;
 }
 void main(void){emit(3);}`)
	if _, err := p.Evaluate(); err == nil || !strings.Contains(err.Error(), "metadata") {
		t.Fatal(err)
	}
}
