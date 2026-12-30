package mcs51

import "testing"

func TestMixedPointerBases(t *testing.T) {
	const src = `
 volatile unsigned char command, sample, response;
 const char *saved;
 char buf[2];
 void save(const char *p){saved=p;}
 char read(const char *p){return p[0];}
 char relay(const char *p){
    char copy[1];
    copy[0]=read(p);
    return read(copy);
 }
 char one(char x){return relay(&x);}
 void main(){while(true){
  if(command==3){while(true){}}
  buf[1]=sample;
  save("XY"+1);
  char a=*saved;
  save(buf+1);
  response=a+*saved+one(sample)+relay(buf+1)+relay("A");
 }}`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	runStorage(t, src, out, []byte{0, 1, 35, 127, 255}, []byte{154, 157, 3, 23, 151})
}
