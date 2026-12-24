package streamproxy

import (
	"io"
	"sync"
)

const tsPacketSize = 188

// ringBuffer is a bounded, thread-safe circular byte buffer for live MPEG-TS streams.
// When full, it drops the oldest bytes aligned to 188-byte TS packets so memory stays
// strictly bounded on low-RAM devices like the Raspberry Pi 3.
type ringBuffer struct {
	mu       sync.Mutex
	notEmpty *sync.Cond
	buf      []byte
	head     int
	used     int
	closed   bool
	err      error
}

func newRingBuffer(capacity int) *ringBuffer {
	if capacity < tsPacketSize*64 {
		capacity = tsPacketSize * 64
	}
	// Align capacity to a multiple of the 188-byte MPEG-TS packet size.
	capacity = (capacity / tsPacketSize) * tsPacketSize
	r := &ringBuffer{buf: make([]byte, capacity)}
	r.notEmpty = sync.NewCond(&r.mu)
	return r
}

func (r *ringBuffer) Cap() int { return len(r.buf) }

func (r *ringBuffer) Len() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.used
}

func (r *ringBuffer) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return 0, io.ErrClosedPipe
	}

	data := p
	capN := len(r.buf)
	if len(data) > capN {
		// Keep only the newest tail that fits, preserving 188-byte alignment when possible.
		skip := len(data) - capN
		if rem := skip % tsPacketSize; rem != 0 {
			skip += tsPacketSize - rem
		}
		if skip < len(data) {
			data = data[skip:]
		} else {
			data = data[len(data)-capN:]
		}
	}

	if overflow := r.used + len(data) - capN; overflow > 0 {
		drop := overflow
		if rem := drop % tsPacketSize; rem != 0 {
			drop += tsPacketSize - rem
		}
		if drop > r.used {
			drop = r.used
		}
		r.head = (r.head + drop) % capN
		r.used -= drop
	}

	tail := (r.head + r.used) % capN
	first := min(len(data), capN-tail)
	copy(r.buf[tail:tail+first], data[:first])
	if second := len(data) - first; second > 0 {
		copy(r.buf[:second], data[first:])
	}
	r.used += len(data)
	r.notEmpty.Signal()
	return len(p), nil
}

func (r *ringBuffer) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for r.used == 0 && !r.closed {
		r.notEmpty.Wait()
	}
	if r.used == 0 {
		if r.err != nil {
			return 0, r.err
		}
		return 0, io.EOF
	}
	capN := len(r.buf)
	n := min(len(p), r.used)
	first := min(n, capN-r.head)
	copy(p[:first], r.buf[r.head:r.head+first])
	if second := n - first; second > 0 {
		copy(p[first:n], r.buf[:second])
	}
	r.head = (r.head + n) % capN
	r.used -= n
	return n, nil
}

func (r *ringBuffer) Close(err error) {
	r.mu.Lock()
	if !r.closed {
		r.closed = true
		r.err = err
	}
	r.notEmpty.Broadcast()
	r.mu.Unlock()
}

// alignTSSync advances data to the first valid MPEG-TS sync byte (0x47),
// confirming a second sync byte 188 bytes later when enough data is present.
func alignTSSync(data []byte) []byte {
	for i := 0; i < len(data); i++ {
		if data[i] != 0x47 {
			continue
		}
		if i+tsPacketSize >= len(data) || data[i+tsPacketSize] == 0x47 {
			return data[i:]
		}
	}
	return data
}
