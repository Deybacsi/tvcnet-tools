// SPDX-License-Identifier: GPL-3.0-or-later

package proto

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"testing"
	"time"
)

func TestCRC16(t *testing.T) {
	// A CRC-16/XMODEM ellenőrző értéke a "123456789"-re 31C3h.
	if got := CRC16([]byte("123456789")); got != 0x31C3 {
		t.Errorf("CRC16 = %04X, kell 31C3", got)
	}
	if got := CRC16(nil); got != 0 {
		t.Errorf("üres CRC16 = %04X, kell 0", got)
	}
}

func TestCasHeader(t *testing.T) {
	// 128 + 16 + 3000 = 3144 byte: 24 teljes rekord (18h), maradék 72 (48h).
	h := CasHeader(3144)
	want := make([]byte, 128)
	want[0], want[2], want[3], want[4] = 0x11, 24, 0, 72
	if !bytes.Equal(h, want) {
		t.Errorf("CasHeader(3144) = % X", h[:8])
	}
	h = CasHeader(200000)
	if h[2] != byte(1562&0xFF) || h[3] != byte(1562>>8) || h[4] != 64 {
		t.Errorf("CasHeader(200000) = % X", h[:8])
	}
	if !IsCas("games/prog.cas") || IsCas("PROG.BIN") {
		t.Error("IsCas")
	}
}

// fakeTVC egy tesztszerver: a kérésekre a reply függvény ad választ.
func fakeTVC(t *testing.T, reply func(op byte, data []byte) (Status, []byte)) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		for {
			var head [2]byte
			if _, err := io.ReadFull(c, head[:]); err != nil {
				return
			}
			body := make([]byte, binary.LittleEndian.Uint16(head[:]))
			if _, err := io.ReadFull(c, body); err != nil {
				return
			}
			st, d := reply(body[0], body[2:])
			out := binary.LittleEndian.AppendUint16(nil, uint16(3+len(d)))
			out = append(out, body[0]|0x80, body[1], byte(st))
			c.Write(append(out, d...))
		}
	}()
	return l.Addr().String()
}

func helloReply() []byte {
	d := []byte{1}
	d = binary.LittleEndian.AppendUint16(d, 1024)
	d = append(d, Text("0.1")...)
	d = append(d, 1)
	d = append(d, Text("NanoSD v1")...)
	return binary.LittleEndian.AppendUint16(d, 12666)
}

func TestHelloAndList(t *testing.T) {
	entry := func(name string, typ byte, size uint32) []byte {
		e := []byte(name + "            ")[:12]
		e = append(e, typ)
		return binary.LittleEndian.AppendUint32(e, size)
	}
	addr := fakeTVC(t, func(op byte, data []byte) (Status, []byte) {
		switch op {
		case OpHello:
			return OK, helloReply()
		case OpList:
			if data[0] == 0 {
				// első lap: két bejegyzés (egy ".", amit a kliens kihagy), van még
				d := append([]byte{2}, entry(".", 0, 0)...)
				return OK, append(append(d, entry("GAMES", 0, 0)...), 1)
			}
			return OK, append(append([]byte{1}, entry("PROG.CAS", 1, 3016)...), 0)
		case OpCd:
			return NotFound, nil
		}
		return BadRequest, nil
	})
	c, err := Dial(addr, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if c.Info.MaxMsg != 1024 || c.Info.Program != "0.1" || !c.Info.SD || c.Info.NanoSD != "NanoSD v1" || c.Info.CopyMax != 12666 {
		t.Errorf("HELLO: %+v", c.Info)
	}
	entries, err := c.List()
	if err != nil {
		t.Fatal(err)
	}
	want := []Entry{{"GAMES", true, 0}, {"PROG.CAS", false, 3016}}
	if len(entries) != 2 || entries[0] != want[0] || entries[1] != want[1] {
		t.Errorf("List = %+v", entries)
	}
	if err := c.Cd("NINCS"); !IsStatus(err, NotFound) {
		t.Errorf("Cd = %v, kell NOT_FOUND", err)
	}
}
