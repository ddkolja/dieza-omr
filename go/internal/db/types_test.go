package db

import (
	"reflect"
	"testing"
)

func TestIntArrayScan(t *testing.T) {
	tests := []struct {
		name    string
		src     any
		want    IntArray
		wantErr bool
	}{
		{"null", nil, nil, false},
		{"string", "{1,2,3}", IntArray{1, 2, 3}, false},
		{"bytes", []byte("{4,5}"), IntArray{4, 5}, false},
		{"empty", "{}", IntArray{}, false},
		{"negative", "{-1,0,7}", IntArray{-1, 0, 7}, false},
		{"spaces", " {1, 2} ", IntArray{1, 2}, false},
		{"not an array", "1,2", nil, true},
		{"bad element", "{1,x}", nil, true},
		{"wrong type", 42, nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got IntArray
			err := got.Scan(tt.src)
			if (err != nil) != tt.wantErr {
				t.Fatalf("Scan(%v) error = %v, wantErr %v", tt.src, err, tt.wantErr)
			}
			if !tt.wantErr && !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("Scan(%v) = %#v, want %#v", tt.src, got, tt.want)
			}
		})
	}
}

func TestIntArrayLiteralRoundTrip(t *testing.T) {
	for _, in := range []IntArray{{}, {1}, {1, 2, 3}, {-5, 0, 99}} {
		var out IntArray
		if err := out.Scan(in.Literal()); err != nil {
			t.Fatalf("Scan(Literal(%v)): %v", in, err)
		}
		if !reflect.DeepEqual(out, in) {
			t.Fatalf("round trip %v -> %q -> %v", in, in.Literal(), out)
		}
	}
}

func TestByteaScan(t *testing.T) {
	var b Bytea
	if err := b.Scan("\x01\x02\x03"); err != nil || !reflect.DeepEqual([]byte(b), []byte{1, 2, 3}) {
		t.Fatalf("string scan = %v, %v", b, err)
	}
	src := []byte{9, 8}
	if err := b.Scan(src); err != nil {
		t.Fatal(err)
	}
	src[0] = 0 // результат не должен делить память с буфером драйвера
	if b[0] != 9 {
		t.Fatal("Bytea shares memory with the driver buffer")
	}
	if err := b.Scan(nil); err != nil || b != nil {
		t.Fatalf("nil scan = %v, %v", b, err)
	}
	if err := b.Scan(1.5); err == nil {
		t.Fatal("want error for unsupported type")
	}
	if got := (Bytea{0xde, 0xad}).Hex(); got != "dead" {
		t.Fatalf("Hex = %q", got)
	}
}

func TestJSONTextScan(t *testing.T) {
	var j JSONText
	if err := j.Scan(`{"a": 1}`); err != nil || j != `{"a": 1}` || j.Empty() {
		t.Fatalf("string scan = %q, %v", j, err)
	}
	if err := j.Scan([]byte(`{"b":2}`)); err != nil || j != `{"b":2}` {
		t.Fatalf("bytes scan = %q, %v", j, err)
	}
	if err := j.Scan(nil); err != nil || !j.Empty() {
		t.Fatalf("nil scan = %q, %v", j, err)
	}
	if err := j.Scan(7); err == nil {
		t.Fatal("want error for unsupported type")
	}
	var v struct{ A int }
	if err := JSONText(`{"A": 5}`).Unmarshal(&v); err != nil || v.A != 5 {
		t.Fatalf("Unmarshal = %+v, %v", v, err)
	}
}
