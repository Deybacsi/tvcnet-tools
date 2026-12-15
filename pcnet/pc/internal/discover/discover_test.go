// SPDX-License-Identifier: GPL-3.0-or-later

package discover

import (
	"context"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestCheckID(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/id" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(`{"device":"TVCnet","protocol":3,"firmware":"v1.2.0","listen":6464}`))
	}))
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")
	d, err := CheckID(context.Background(), host, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if d.IP != "127.0.0.1" || d.Listen != 6464 || d.Firmware != "v1.2.0" || d.Protocol != 3 {
		t.Errorf("CheckID = %+v", d)
	}
	if d.Addr() != "127.0.0.1:6464" {
		t.Errorf("Addr = %s", d.Addr())
	}

	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"device":"router"}`))
	}))
	defer other.Close()
	if _, err := CheckID(context.Background(), strings.TrimPrefix(other.URL, "http://"), time.Second); err == nil {
		t.Error("egy nem TVCnet válasz is jó lett")
	}
}

// name egy DNS név címkékkel.
func name(s string) []byte {
	var b []byte
	for _, l := range strings.Split(s, ".") {
		b = append(append(b, byte(len(l))), l...)
	}
	return append(b, 0)
}

func rr(nameBytes []byte, typ uint16, data []byte) []byte {
	b := append([]byte{}, nameBytes...)
	b = binary.BigEndian.AppendUint16(b, typ)
	b = binary.BigEndian.AppendUint16(b, 1)
	b = binary.BigEndian.AppendUint32(b, 120)
	b = binary.BigEndian.AppendUint16(b, uint16(len(data)))
	return append(b, data...)
}

func TestParseRecords(t *testing.T) {
	// Egy mDNS válasz, mint amit az ESP32 adhat: PTR, SRV, TXT, A; névtömörítéssel.
	msg := make([]byte, 12)
	binary.BigEndian.PutUint16(msg[2:], 0x8400)
	binary.BigEndian.PutUint16(msg[6:], 4)
	svcOff := len(msg)
	// a példány neve: "tvcnet" címke + mutató a szolgáltatás nevére
	inst := append(name("tvcnet")[:7:7], 0xC0, byte(svcOff))
	msg = append(msg, rr(name("_tvcnet._tcp.local"), typePTR, inst)...)
	srv := []byte{0, 0, 0, 0, 0, 80}
	srv = append(srv, name("tvcnet.local")...)
	msg = append(msg, rr(inst, typeSRV, srv)...)
	msg = append(msg, rr(inst, typeTXT, append([]byte{11}, "listen=6464"...))...)
	msg = append(msg, rr(name("tvcnet.local"), typeA, []byte{192, 168, 0, 10})...)

	recs, err := parseRecords(msg)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 4 {
		t.Fatalf("%d rekord, kell 4", len(recs))
	}
	target, _, err := readName(msg, recs[0].off)
	if err != nil || target != "tvcnet._tvcnet._tcp.local" {
		t.Errorf("PTR cél = %q, %v", target, err)
	}
	if recs[1].name != "tvcnet._tvcnet._tcp.local" || binary.BigEndian.Uint16(recs[1].data[4:]) != 80 {
		t.Errorf("SRV = %+v", recs[1])
	}
	if recs[3].name != "tvcnet.local" || string(recs[3].data) != string([]byte{192, 168, 0, 10}) {
		t.Errorf("A = %+v", recs[3])
	}
	q := buildQuery("_tvcnet._tcp.local", typePTR)
	if len(q) != 12+len(name("_tvcnet._tcp.local"))+4 || q[5] != 1 {
		t.Errorf("buildQuery = % X", q)
	}
}
