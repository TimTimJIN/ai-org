package funcsize

import (
	"reflect"
	"testing"
	"testing/fstest"
)

func TestScan(t *testing.T) {
	source := func(s string) *fstest.MapFile { return &fstest.MapFile{Data: []byte("package p\n" + s)} }
	bad := source("func (")
	for _, tc := range []struct {
		name  string
		files fstest.MapFS
		want  []Func
	}{
		{"なし", fstest.MapFS{"vendor/a.go": bad, "a/testdata/b.go": bad, "a_test.go": bad, "a.txt": bad}, nil},
		{"構文", fstest.MapFS{"a.go": bad}, nil},
		{"宣言だけ", fstest.MapFS{"a.go": source("func F()")}, []Func{}},
		{"同名", fstest.MapFS{
			"a_windows.go": source("func F(){if true{}}\nfunc init(){}\nfunc init(){for{}}"),
			"a_linux.go":   source("func F(){}"),
			"sub/a.go":     source("func (x *A[T,U]) F(){ _=func(){if true{};_=func(){}};_=func(){} }\nfunc (x B[T]) F(){}"),
		}, []Func{
			{Key{".", "", "F", false}, 2, "a_windows.go", 2},
			{Key{".", "", "F", false}, 1, "a_linux.go", 2},
			{Key{".", "", "init", false}, 2, "a_windows.go", 4},
			{Key{".", "", "init", false}, 1, "a_windows.go", 3},
			{Key{"sub", "A", "F", false}, 1, "sub/a.go", 2},
			{Key{"sub", "A", "F", true}, 2, "sub/a.go", 2},
			{Key{"sub", "A", "F", true}, 1, "sub/a.go", 2},
			{Key{"sub", "A", "F", true}, 1, "sub/a.go", 2},
			{Key{"sub", "B", "F", false}, 1, "sub/a.go", 3},
		}},
		{"分岐", fstest.MapFS{"x.go": source(`var x = func(){
 if a && b || c {} 
 for range xs {}
 for {}
 switch y {case 1,2: case 3: default:}
 select {case <-ch: default:}
 }`)}, []Func{{Key{".", "", "", true}, 9, "x.go", 2}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Scan(tc.files)
			if (err != nil) != (tc.want == nil) || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("結果 %v, %v、期待 %v", got, err, tc.want)
			}
		})
	}
}
