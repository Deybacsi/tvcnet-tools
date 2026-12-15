// SPDX-License-Identifier: GPL-3.0-or-later

package discover

// Egyszerű mDNS lekérdezés (RFC 6762) a szabványos könyvtárral.
//
// Az mDNS ugyanaz a csomagformátum, mint a DNS, csak a kérdés a
// 224.0.0.251:5353 multicast címre megy, és a helyi hálózat eszközei maguk
// válaszolnak. Ha a kérdés nem az 5353-as portról jön (itt az operációs
// rendszer ad egy szabad portot), a válaszoló a választ közvetlenül
// (unicast) a kérdezőnek küldi vissza (RFC 6762, 6.7 fejezet), így nem kell
// a multicast csoportba belépni. A kérdés QU bitje is unicast választ kér.
//
// A DNS csomag:
//
//	fejléc (12 byte): ID, jelzők, a kérdések és a három rekordszakasz darabszáma
//	kérdések: név, típus (2), osztály (2)
//	rekordok: név, típus (2), osztály (2), TTL (4), adathossz (2), adat
//
// A név címkék sorozata (hossz byte + karakterek, a végén 0), vagy egy
// tömörítő mutató (a felső két bit 11, a többi 14 bit egy korábbi név helye).

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"strconv"
	"strings"
	"time"
)

const (
	typeA   = 1
	typePTR = 12
	typeTXT = 16
	typeSRV = 33
)

var mdnsAddr = &net.UDPAddr{IP: net.IPv4(224, 0, 0, 251), Port: 5353}

// record egy válaszrekord (a csomag mindhárom rekordszakaszából).
type record struct {
	name string
	typ  uint16
	data []byte // a rekord adata
	off  int    // az adat helye a csomagban (a névtömörítéshez kell)
}

// buildQuery egy kérdés csomagja.
func buildQuery(name string, qtype uint16) []byte {
	msg := make([]byte, 12)
	binary.BigEndian.PutUint16(msg[4:], 1) // egy kérdés
	for _, label := range strings.Split(strings.TrimSuffix(name, "."), ".") {
		msg = append(msg, byte(len(label)))
		msg = append(msg, label...)
	}
	msg = append(msg, 0)
	msg = binary.BigEndian.AppendUint16(msg, qtype)
	msg = binary.BigEndian.AppendUint16(msg, 0x8001) // QU bit + IN osztály
	return msg
}

// readName egy név a csomag off helyén; a név utáni helyet is visszaadja.
func readName(msg []byte, off int) (string, int, error) {
	var labels []string
	next := -1 // a név utáni hely, ha mutatóval ugrottunk
	for jumps := 0; ; {
		if off >= len(msg) {
			return "", 0, errors.New("csonka név")
		}
		l := int(msg[off])
		switch {
		case l == 0:
			off++
			if next < 0 {
				next = off
			}
			return strings.Join(labels, "."), next, nil
		case l&0xC0 == 0xC0:
			if off+1 >= len(msg) || jumps > 20 {
				return "", 0, errors.New("hibás névmutató")
			}
			if next < 0 {
				next = off + 2
			}
			off = int(binary.BigEndian.Uint16(msg[off:]) & 0x3FFF)
			jumps++
		default:
			if off+1+l > len(msg) {
				return "", 0, errors.New("csonka címke")
			}
			labels = append(labels, string(msg[off+1:off+1+l]))
			off += 1 + l
		}
	}
}

// parseRecords a csomag összes rekordja (a kérdéseket átugorja).
func parseRecords(msg []byte) ([]record, error) {
	if len(msg) < 12 {
		return nil, errors.New("túl rövid csomag")
	}
	qd := int(binary.BigEndian.Uint16(msg[4:]))
	n := int(binary.BigEndian.Uint16(msg[6:])) + int(binary.BigEndian.Uint16(msg[8:])) +
		int(binary.BigEndian.Uint16(msg[10:]))
	off := 12
	for i := 0; i < qd; i++ {
		_, o, err := readName(msg, off)
		if err != nil {
			return nil, err
		}
		off = o + 4
	}
	var out []record
	for i := 0; i < n; i++ {
		name, o, err := readName(msg, off)
		if err != nil {
			return out, err
		}
		if o+10 > len(msg) {
			return out, errors.New("csonka rekord")
		}
		typ := binary.BigEndian.Uint16(msg[o:])
		dl := int(binary.BigEndian.Uint16(msg[o+8:]))
		if o+10+dl > len(msg) {
			return out, errors.New("csonka rekord adat")
		}
		out = append(out, record{name: name, typ: typ, data: msg[o+10 : o+10+dl], off: o + 10})
		off = o + 10 + dl
	}
	return out, nil
}

// reply egy beérkezett válasz: a küldő címe és a rekordok.
type reply struct {
	src  net.IP
	msg  []byte
	recs []record
}

// query elküldi a kérdést, és wait ideig gyűjti a válaszokat.
func query(ctx context.Context, name string, qtype uint16, wait time.Duration) []reply {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{})
	if err != nil {
		return nil
	}
	defer conn.Close()
	if _, err := conn.WriteToUDP(buildQuery(name, qtype), mdnsAddr); err != nil {
		return nil
	}
	deadline := time.Now().Add(wait)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	conn.SetReadDeadline(deadline)
	var out []reply
	buf := make([]byte, 9000)
	for {
		n, src, err := conn.ReadFromUDP(buf)
		if err != nil {
			return out
		}
		msg := append([]byte(nil), buf[:n]...)
		recs, _ := parseRecords(msg)
		out = append(out, reply{src: src.IP, msg: msg, recs: recs})
	}
}

func sameName(a, b string) bool {
	return strings.EqualFold(strings.TrimSuffix(a, "."), strings.TrimSuffix(b, "."))
}

// mdnsService a _tvcnet._tcp szolgáltatás példányai: "cím:port" (a HTTP port).
//
// A válaszban: PTR (szolgáltatás -> példány neve), SRV (példány -> gép neve
// és port), TXT (példány -> protocol=3, listen=6464), A (gép neve -> IP). Ha
// az A rekord hiányzik, a válasz küldőjének címe az IP.
func mdnsService(ctx context.Context, wait time.Duration) []string {
	const service = "_tvcnet._tcp.local"
	var out []string
	for _, r := range query(ctx, service, typePTR, wait) {
		instances := map[string]bool{}
		for _, rec := range r.recs {
			if rec.typ == typePTR && sameName(rec.name, service) {
				if inst, _, err := readName(r.msg, rec.off); err == nil {
					instances[strings.ToLower(inst)] = true
				}
			}
		}
		if len(instances) == 0 {
			continue
		}
		port, target := 80, ""
		for _, rec := range r.recs {
			if rec.typ == typeSRV && instances[strings.ToLower(rec.name)] && len(rec.data) >= 6 {
				port = int(binary.BigEndian.Uint16(rec.data[4:]))
				target, _, _ = readName(r.msg, rec.off+6)
			}
		}
		ip := r.src.String()
		for _, rec := range r.recs {
			if rec.typ == typeA && len(rec.data) == 4 && target != "" && sameName(rec.name, target) {
				ip = net.IP(rec.data).String()
			}
		}
		out = append(out, net.JoinHostPort(ip, strconv.Itoa(port)))
	}
	return out
}

// mdnsHost egy .local név IPv4 címei mDNS-sel.
func mdnsHost(ctx context.Context, name string, wait time.Duration) []string {
	var out []string
	for _, r := range query(ctx, name, typeA, wait) {
		for _, rec := range r.recs {
			if rec.typ == typeA && len(rec.data) == 4 && sameName(rec.name, name) {
				out = append(out, net.IP(rec.data).String())
			}
		}
	}
	return out
}
