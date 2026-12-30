package mcs51

import "testing"

func TestAggregateCallbacks(t *testing.T) {
	checkComposition(t, `
 typedef struct {int x,y;} Point;
 typedef int (*Read)(Point);
 typedef Point (*Move)(Point,int);
 int sum(Point v){return v.x+v.y;}
 int diff(Point v){return v.x-v.y;}
 Point left(Point v,int n){v.x-=n;return v;}
 Point right(Point v,int n){v.x+=n;return v;}
 struct Ops {Move move;};
 Point apply(Move fn,Point v){return fn(v,2);}
 `, `
 Point p={8,3};
 Read read=i&1?sum:diff;
 Move ops[2]={left,right};
 struct Ops o={ops[i&1]};
 Point q=o.move(p,1);
 Point r=apply(o.move,p);
 response=read(q)+r.x+ops[i&1](p,3).x+p.x;
 `, []byte{23, 41, 23, 41})
}

func TestGroupedRows(t *testing.T) {
	checkComposition(t, `
 int m[2][3]={{1,2,3},{4,5,6}};
 int (*rows[2])[3]={m,m+1};
 int (*selectRow(int j))[3]{return rows[j];}
 int get(int (*p)[3]){return p[0][2];}
 `, `
 int ((*(local[2])))[3]={m+1,m};
 int (*p)[3]=selectRow(i&1);
 response=get(local[i&1])+rows[i&1][0][1]+p[0][0]+sizeof rows+sizeof rows[0]+sizeof *rows+sizeof rows[i++][0]+i;
 `, []byte{23, 27, 25, 29})
}

func TestPointerCallbacks(t *testing.T) {
	checkComposition(t, `
 int a,b;
 int *first(void){return &a;}
 int *second(void){return &b;}
 typedef int *(*Get)(void);
 int *read(Get get){return get();}
 `, `
 int *(*get)(void)=i&1?first:second;
 int *p=read(get);
 *p=i+4;
 response=*get();
 `, []byte{4, 5, 6, 7})
}

func TestCallbackSlotDeclarator(t *testing.T) {
	checkComposition(t, `
 int add(int x){return x+1;}
 int sub(int x){return x-1;}
 void replace(int (**s)(int)){*s=sub;}
 `, `
 int (*f)(int)=add;
 int (**slot)(int)=&f;
 if(i&1)replace(slot);
 response=(*slot)(i);
 `, []byte{1, 0, 3, 2})
}

func TestQualifiedGeneric(t *testing.T) {
	checkComposition(t, `
 typedef int *Ptr;
 `, `
 int x=i;
 Ptr p=&x;
 const Ptr *q=&p;
 response=_Generic(q,int **:1,int *const *:2)+_Generic(&p,int **:4,default:0)+**q;
 `, []byte{6, 7, 8, 9})
}

func TestRowPointerParameter(t *testing.T) {
	checkComposition(t, `
 int get(int (*p)[3]){return p[0][0];}
 int pick(int (**p)[3],int j){return p[j][0][1]+get(p[j])+sizeof p[j]+sizeof *p;}
 typedef int (*RowPtr)[3];
 int pass(RowPtr *p,int j){return pick(p,j);}
 int forward(int (*p[])[3],int j){return pass(p,j);}
 `, `
 int m[2][3]={{1,2,3},{4,5,6}};
 int (*rows[])[3]={m,m+1};
 int (**q)[3]=rows;
 response=forward(q,i&1)+get(q[i&1])+q[0][0][2];
 `, []byte{11, 20, 11, 20})
}

func TestRecursiveDeclarators(t *testing.T) {
	checkComposition(t, `
 int m[2][3]={{1,2,3},{4,5,6}};
 int (*rows[4])[3]={m,m+1,m,m+1};
 int (*(*p)[4])[3]=&rows;
 int read(int (*(*a)[4])[3],int j){return a[0][j][0][0];}
 int (*first(void))[3]{return m;}
 int (*last(void))[3]{return m+1;}
 `, `
 int (*(*f)(void))[3]=i&1?first:last;
 int (*r)[3]=f();
 int (*(*q)[4])[3]=&rows;
 response=(*p)[i][0][1]+read(q,i)+r[0][2]+sizeof(int (*(*)(void))[3])+sizeof(int (*[4])[3])+sizeof p[0][i][0];
 `, []byte{25, 28, 25, 28})
}

func TestAbstractRowTypes(t *testing.T) {
	checkComposition(t, `
 int apply(int f(int),int x){return f(x);}
 int inc(int x){return x+1;}
 `, `
 int row[3]={2,4,6};
 int *p=row;
 int (*q)[3]=(int (*)[3])p;
 response=apply(inc,q[0][i%3])+_Generic(q,int *:0,int (*)[3]:1);
 `, []byte{4, 6, 8, 4})
}
