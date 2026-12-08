package main

import (
	"bytes"
	"testing"
)

func TestSplitAUs(t *testing.T) {
	aud4 := []byte{0, 0, 0, 1, 9, 0xf0}
	aud3 := []byte{0, 0, 1, 9, 0xf0}
	idr := []byte{0, 0, 0, 1, 0x65, 1, 2, 3}
	p := []byte{0, 0, 1, 0x41, 4, 5}
	var stream []byte
	stream = append(stream, aud4...)
	stream = append(stream, idr...)
	stream = append(stream, aud3...)
	stream = append(stream, p...)
	stream = append(stream, aud4...)
	stream = append(stream, p...)
	var got [][]byte
	splitAUs(bytes.NewReader(stream), func(au []byte) { got = append(got, au) })
	if len(got) != 3 {
		t.Fatalf("want 3 AUs, got %d", len(got))
	}
	if !isKey(got[0]) || isKey(got[1]) || isKey(got[2]) {
		t.Fatalf("keyframe detection wrong")
	}
	if !bytes.Equal(got[1], append(append([]byte{}, aud3...), p...)) {
		t.Fatalf("AU 2 content wrong: %v", got[1])
	}
}
