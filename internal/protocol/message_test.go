package protocol

import "testing"

func TestDecode(t *testing.T) {
	for _, code := range []byte{7, 8, 0x10, 0x11} {
		p := []byte{code}
		if code >= 0x10 {
			p = append(p, 0xf9, 0, 0)
		}
		direct := code == 7 || code == 0x10
		if direct {
			p = append(p, 1, 2, 3, 4, 5, 6, 255, 2, 1, 0, 0, 0, 9, 8, 7, 6)
		} else {
			p = append(p, 4, 0x42, 0, 1, 0, 0, 0)
		}
		for i := range p {
			if _, ok := Decode(p[:i]); ok {
				t.Fatalf("accepted truncated %x", p[:i])
			}
		}
		if !direct {
			p = append(p, "Alice: "...)
		}
		m, ok := Decode(append(p, "Test"...))
		if !ok || m.Direct != direct || m.Time.Unix() != 1 || m.Text != "Test" {
			t.Fatal(m)
		}
		if direct && m.Sender != "010203040506" {
			t.Fatal(m)
		}
		if !direct && (m.Sender != "Alice" || m.Slot != 4 || m.Path&63 != 2) {
			t.Fatal(m)
		}
		if code >= 0x10 && (m.SNR == nil || *m.SNR != -1.75) {
			t.Fatal(m)
		}
	}
}
