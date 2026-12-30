package ir

import "testing"

func TestConstexpr(t *testing.T) {
	mustParseIR(t, `
 constexpr unsigned char pages={8};
 constexpr unsigned char width=128;
 struct Setting { unsigned char columns; int count; };
 constexpr struct Setting cfg={.count=pages,.columns=width};
 static_assert(cfg.columns==128 && cfg.count==8);
 constexpr unsigned total=pages*width;
 enum { last=total-1 };
 static_assert(last==1023 && sizeof(pages)==1);
 static_assert(_Generic(pages,unsigned char:1,default:0));
 constexpr signed char delta=-2;
 static_assert(delta<0);
 static constexpr float x=47u;
 static_assert((int)x==47);
 constexpr unsigned char icons[]={pages,3,2};
 int a[pages]; const unsigned char *ptr=&pages;
 void main(void) {
  constexpr struct Setting local={pages,total};
  constexpr int k=local.count/width;
  static constexpr unsigned end=k+1;
  int row[k];
  static_assert(sizeof row==16 && end==9);
  { constexpr int pages=2; static_assert(pages==2); }
  static_assert(pages==8);
  a[0]=icons[2]+*ptr;
 }`)
	for _, src := range []string{
		"constexpr int x;", "constexpr int a=1,b=2;", "constexpr int x=1; void f(){int *p=&x;}", "extern constexpr int x=1;", "volatile constexpr int x=1;", "constexpr _Atomic(int) x=1;",
		"constexpr unsigned char x=256;", "constexpr unsigned x=-1;", "constexpr int x=1.25;",
		"constexpr float x=16777217UL;", "constexpr unsigned char x[]={256};", "constexpr int x=x;",
		"int f(void){constexpr int x=1; x++;return x;}",
		"int f(int n){constexpr int x=n; return x;}",
		"int f(int n){constexpr int x[n]={1};return 0;}",
	} {
		if _, err := Parse([]byte(src + " void main(void){}")); err == nil {
			t.Errorf("accepted %s", src)
		}
	}
}
