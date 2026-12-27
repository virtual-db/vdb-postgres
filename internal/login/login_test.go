package login

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestChannelBindingIsNotOffered(t *testing.T) {
	in := append(binary.BigEndian.AppendUint32(nil, authSASL), "SCRAM-SHA-256-PLUS\x00SCRAM-SHA-256\x00\x00"...)
	want := append(binary.BigEndian.AppendUint32(nil, authSASL), "SCRAM-SHA-256\x00\x00"...)
	if got := withoutChannelBinding(in); !bytes.Equal(got, want) {
		t.Fatalf("%q", got)
	}
}

func TestClientCouldBind(t *testing.T) {
	answer := func(first string) []byte {
		b := binary.BigEndian.AppendUint32([]byte("SCRAM-SHA-256\x00"), uint32(len(first)))
		return append(b, first...)
	}
	if !clientCouldBind(answer("y,,n=,r=abc")) || clientCouldBind(answer("n,,n=,r=abc")) || clientCouldBind([]byte("x")) {
		t.Fatal("wrong reading of SCRAM's first message")
	}
}

func TestReadRefusesImpossibleLengths(t *testing.T) {
	for _, n := range []uint32{3, longest + 1} {
		if _, _, err := read(bytes.NewReader(binary.BigEndian.AppendUint32([]byte{'R'}, n))); err == nil {
			t.Errorf("length %d was accepted", n)
		}
	}
}
