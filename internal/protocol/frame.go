package protocol

import (
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"time"
)

func ReadFrame(r io.Reader, direction byte) ([]byte, error) {
	var h [3]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return nil, err
	}
	n := binary.LittleEndian.Uint16(h[1:])
	if h[0] != direction || n == 0 {
		return nil, fmt.Errorf("invalid frame header %x", h)
	}
	p := make([]byte, n)
	_, err := io.ReadFull(r, p)
	return p, err
}

func WriteFrame(c net.Conn, direction byte, p []byte) error {
	c.SetWriteDeadline(time.Now().Add(10 * time.Second))
	frame := append([]byte{direction, byte(len(p)), byte(len(p) >> 8)}, p...)
	_, err := c.Write(frame)
	return err
}
