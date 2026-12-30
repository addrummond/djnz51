package mcs51

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/cpp"
	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/place"
)

func TestEmbeddedPages(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "main.c")
	data := make([]byte, 768)
	for j := range data {
		data[j] = byte(j*13 + j/256 + 7)
	}
	src := `
volatile unsigned char command,sample,response;
const unsigned char bytes[]={
#embed "bytes.bin"
};
static_assert(sizeof(bytes)==768);
const unsigned char *start=&bytes[512];
unsigned char read(const unsigned char *p){return *p;}
void main(void){
 while(1){
  if(command==3){while(1){}}
  unsigned i=sample;
  if(i<64) response=bytes[i+240];
  else if(i<128)response=read(&bytes[256+i]);
  else if(i<192)response=start[i];
  else response=bytes[i];
 }
}`
	if err := os.WriteFile(path, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	cache := buildCache{dir: t.TempDir()}
	for iteration := range 2 {
		data[256] += byte(iteration)
		if err := os.WriteFile(filepath.Join(dir, "bytes.bin"), data, 0600); err != nil {
			t.Fatal(err)
		}
		unit, err := cpp.Process(path, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		out, err := cache.measure([]ir.Unit{{Name: path, Source: unit}}, Options{})
		if err != nil {
			t.Fatal(err)
		}
		if out.Map.Code["bytes"] == 0 || out.Map.Locations["bytes"].Space != place.Unspecified {
			t.Fatal(out.Map)
		}
		inputs := []byte{0, 15, 16, 63, 64, 127, 128, 191, 192, 255}
		want := []byte{data[240], data[255], data[256], data[303], data[320], data[383], data[640], data[703], data[192], data[255]}
		runStorage(t, string(unit), out, inputs, want)
	}
}

func TestLargeCodeIndexes(t *testing.T) {
	for _, tc := range []struct {
		name, decl, body string
		want             []byte
	}{
		{"record", "struct S{unsigned char tag;unsigned word;};const struct S table[200]={[85]={1,0x1234},[199]={2,0xabcd}};", "response=table[sample].word>>8;", []byte{0x12, 0xab}},
		{"words", "const unsigned table[300]={[170]=0x1234,[284]=0xabcd};", "response=table[sample+85]>>8;", []byte{0x12, 0xab}},
		{"rows", "const unsigned char table[200][4]={[85]={1,2},[199]={3,4}};", "response=table[sample][1];", []byte{2, 4}},
		{"cursor", "const unsigned table[300]={[170]=0x1234,[284]=0xabcd};const unsigned *p;", "p=&table[sample+85];response=*p>>8;", []byte{0x12, 0xab}},
		{"narrow", "const unsigned char table[500]={[85]=33,[199]=44};", "response=table[sample];", []byte{33, 44}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := "volatile unsigned char command,sample,response;" + tc.decl + "void main(){while(1){if(command==3){while(1){}}" + tc.body + "}}"
			out, err := Compile([]byte(src), false)
			if err != nil {
				t.Fatal(err)
			}
			if tc.name == "narrow" && strings.Contains(out.Listing, "ADD [131]") {
				t.Fatal("unnecessary high byte")
			}
			runStorage(t, src, out, []byte{85, 199}, tc.want)
		})
	}
}
