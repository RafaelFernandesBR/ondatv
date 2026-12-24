package streamproxy

import (
	"bytes"
	"io"
	"testing"
)

func makeTSPacket(id byte) []byte {
	pkt := make([]byte, tsPacketSize)
	pkt[0] = 0x47
	pkt[1] = id
	return pkt
}

func TestRingBufferWrapAndTSAlignedOverflow(t *testing.T) {
	r := newRingBuffer(tsPacketSize * 64)
	if r.Cap()%tsPacketSize != 0 {
		t.Fatalf("Cap %d not aligned to %d", r.Cap(), tsPacketSize)
	}

	// Write 80 distinct TS packets into a 64-packet ring -> oldest 16 dropped, aligned to 188B.
	for i := 0; i < 80; i++ {
		if _, err := r.Write(makeTSPacket(byte(i))); err != nil {
			t.Fatal(err)
		}
	}
	if r.Len() != tsPacketSize*64 {
		t.Fatalf("Len = %d, want %d", r.Len(), tsPacketSize*64)
	}

	got := make([]byte, tsPacketSize)
	if n, err := r.Read(got); err != nil || n != tsPacketSize {
		t.Fatalf("Read = %d, %v", n, err)
	}
	if got[0] != 0x47 || got[1] != 16 {
		t.Errorf("first surviving packet = [%#x %d], want [0x47 16]", got[0], got[1])
	}

	r.Close(io.EOF)
	rest, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if len(rest) != tsPacketSize*63 {
		t.Fatalf("remaining bytes = %d, want %d", len(rest), tsPacketSize*63)
	}
	if rest[0] != 0x47 || rest[1] != 17 || rest[len(rest)-tsPacketSize+1] != 79 {
		t.Errorf("unexpected packet sequence after overflow")
	}
}

func TestAlignTSSync(t *testing.T) {
	p1 := makeTSPacket(1)
	p2 := makeTSPacket(2)
	garbage := append([]byte{0x00, 0x47, 0x99, 0xaa}, append(p1, p2...)...)
	aligned := alignTSSync(garbage)
	if !bytes.Equal(aligned, append(p1, p2...)) {
		t.Errorf("alignTSSync failed: got len %d first bytes [%#x %d]", len(aligned), aligned[0], aligned[1])
	}
}
