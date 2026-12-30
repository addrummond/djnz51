package ir

import "testing"

func TestNullPointerConstraints(t *testing.T) {
	// Neither a runtime zero nor a nonzero integer constant qualifies.
	for _, expr := range []string{"x", "x-x", "1+2", "0.0", "1.0==2.0", "(int)(1.0-1.0)"} {
		for _, use := range []string{"p=", "f=", "p=x?p:", "f=x?f:"} {
			src := "void main(void){int x=0,*p=0;void (*f)(void)=0;" + use + expr + ";}"
			if _, err := Parse([]byte(src)); err == nil {
				t.Errorf("accepted %s", src)
			}
		}
	}
}
