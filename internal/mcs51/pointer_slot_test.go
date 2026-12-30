package mcs51

import "testing"

func TestPointerSlotsAndDifference(t *testing.T) {
	const src = `
volatile unsigned char command, sample, response;
int first(int a[static 1]) { return a[0]; }
void pick(int **p,int *v[static 2], unsigned i) {
    *p=v[i];
    **p+=1;
}
void main(void) {
    while(1) {
        if(command==3){while(1){}}
        unsigned x=sample;
        int a[4]={1,4,9,16};
        int *v[2]={a,a+2};
        int *p=a;
        int **q=&p;
        pick(q,v,x&1);
        int delta=(p+1)-a;
        int neg=(a+1)-p;
        response=first(p)+**q+*v[0]+delta*7+neg;
    }
}`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	runStorage(t, src, out, []byte{0, 1, 2, 255}, []byte{14, 41, 14, 41})
}
