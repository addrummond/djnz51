package mcs51

import (
	"fmt"
	"strings"
	"testing"
)

func TestManyParameters(t *testing.T) {
	var formals, actuals []string
	for j := range 127 {
		formals = append(formals, fmt.Sprintf("unsigned char x%d", j))
		actuals = append(actuals, fmt.Sprintf("i+%d", j))
	}
	params := strings.Join(formals, ",")
	args := strings.Join(actuals, ",")
	checkComposition(t, "unsigned char f("+params+"){return x0+x8+x126;}", "response=f("+args+");", []byte{134, 137, 140, 143})
	checkComposition(t, "int g("+strings.ReplaceAll(params, "unsigned char", "int")+"){return x126;}", "response=g("+args+");", []byte{126, 127, 128, 129})
	checkComposition(t, "struct R{unsigned char n;};struct R f("+params+",...){struct R r={x126};return r;}", "response=f("+args+",42).n;", []byte{126, 127, 128, 129})
}

func TestManyRuntimeArguments(t *testing.T) {
	checkComposition(t, `
 typedef unsigned char B;
 typedef int (*Op)(B,B,B,B,B,B,B,B,B,B);
 int sum(B a,B b,B c,B d,B e,B f,B g,B h,B j,B k){return a+b+c+d+e+f+g+h+j+k;}
 int sub(B a,B b,B c,B d,B e,B f,B g,B h,B j,B k){return a+b+c+d+e+f+g+h+j-k;}
 int last(B a,B b,B c,B d,B e,B f,B g,B h,B j,B k,B *p){return *p+k;}
 `, `
 B v=i+2;
 Op op=i&1?sum:sub;
 response=op(sample,sample,sample,sample,sample,sample,sample,sample,sample,sample)+last(i,i,i,i,i,i,i,i,i,i,&v);
 `, []byte{2, 14, 22, 38})
}
