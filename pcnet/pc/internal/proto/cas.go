// SPDX-License-Identifier: GPL-3.0-or-later

package proto

import "strings"

// CRC16 a CRC-16/XMODEM: polinom 1021h, kezdőérték 0, tükrözés és végső XOR
// nélkül. A TVC ugyanezt számolja a READ_CLOSE és a WRITE_CLOSE válaszához.
//
// Byte-onként: a byte a CRC felső byte-jába kerül (XOR), aztán nyolcszor egy
// bittel balra, és ha a kilépő bit 1 volt, XOR 1021h.
func CRC16(data []byte) uint16 {
	var crc uint16
	for _, b := range data {
		crc ^= uint16(b) << 8
		for i := 0; i < 8; i++ {
			if crc&0x8000 != 0 {
				crc = crc<<1 ^ 0x1021
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}

// CasHeaderSize a .CAS fájl elején álló fejléc mérete.
const CasHeaderSize = 128

// IsCas megmondja, hogy a név (vagy útvonal) .CAS-ra végződik-e.
func IsCas(name string) bool {
	return strings.HasSuffix(strings.ToUpper(name), ".CAS")
}

// CasHeader a .CAS fájl 128 byte-os fejléce a teljes fájlméretből (a
// fejléccel együtt): 00h = 11h, 02h-03h = a teljes 128 byte-os rekordok
// száma, 04h = a maradék byte-ok száma, a többi 0.
//
// A NanoSD egy .CAS fájl olvasásakor levágja a fejlécet, ezért letöltéskor
// a PC ezzel építi újra (a protokoll leírás 5. fejezete). A TVC a COPY-nál
// ugyanígy csinálja.
func CasHeader(fullSize int) []byte {
	h := make([]byte, CasHeaderSize)
	h[0] = 0x11
	h[2] = byte(fullSize / 128)
	h[3] = byte(fullSize / 128 >> 8)
	h[4] = byte(fullSize % 128)
	return h
}

// WithCasHeader a NanoSD-től kapott adat elé teszi az újraépített fejlécet.
func WithCasHeader(data []byte) []byte {
	return append(CasHeader(len(data)+CasHeaderSize), data...)
}
