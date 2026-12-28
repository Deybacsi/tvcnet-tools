// SPDX-License-Identifier: GPL-3.0-or-later

// Package proto a PCnet protokoll PC oldala: az üzenetek keretezése, a
// műveleti és állapotkódok, és egy kapcsolat a PCnet TVC programhoz.
//
// A protokoll leírása: docs/PCNET_PROTOKOLL.md. Röviden:
//
//	kérés (PC -> TVC):  LEN (2) | OP (1) | SEQ (1) | adat
//	válasz (TVC -> PC): LEN (2) | OP+80h (1) | SEQ (1) | ST (1) | adat
//
// A LEN az utána következő byte-ok száma, minden szám alsó byte-tal kezdődik.
// Egyszerre egy kérés lehet úton: a PC megvárja a választ, mielőtt a
// következőt küldi. Ezért itt nincs párhuzamosság, egy Conn-t egyszerre csak
// egy goroutine használhat.
package proto

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"time"
)

// Műveletek (a kérés OP mezője).
const (
	OpHello      byte = 0x01
	OpBye        byte = 0x02
	OpDrive      byte = 0x03 // a 2-es verziótól
	OpPwd        byte = 0x10
	OpCd         byte = 0x11
	OpList       byte = 0x12
	OpMkdir      byte = 0x13
	OpRmdir      byte = 0x14
	OpDelete     byte = 0x15
	OpReadOpen   byte = 0x20
	OpRead       byte = 0x21
	OpReadClose  byte = 0x22
	OpWriteOpen  byte = 0x30
	OpWrite      byte = 0x31
	OpWriteClose byte = 0x32
	OpCopy       byte = 0x40
)

// Version a PCnet protokoll verziója, amit ez a kliens ismer (a HELLO-ban
// megy). Az 1-es TVC programot is kezeli (egy meghajtó: a NanoSD).
const Version = 2

// DefaultPort a TVCnet LISTEN alapportja.
const DefaultPort = 6464

// Status a válasz állapotkódja (ST mező).
type Status byte

// Állapotkódok (a protokoll leírás 4.2 fejezete).
const (
	OK         Status = 0x00
	NotFound   Status = 0x01
	Exists     Status = 0x02
	NoSD       Status = 0x03
	TooBig     Status = 0x04
	IOError    Status = 0x05
	BadRequest Status = 0x06
	NotOpen    Status = 0x07
	BadName    Status = 0x08
	Aborted    Status = 0x09
	ReadOnly   Status = 0x0A // a 2-es verziótól: a meghajtó csak olvasható

	// Ezeket csak a PC oldali tárolók adják (a TVCnet flash, flash.Client),
	// a PCnet TVC nem küldi őket.
	NotSupported Status = 0x40 // a tároló nem tud ilyet (pl. könyvtárat)
	Full         Status = 0x41 // betelt a tároló
	Busy         Status = 0x42 // a TVCnet most nem ír, mert a TVC éppen beszél vele
)

// String az állapot magyar leírása, a felhasználónak szóló üzenetekhez.
func (s Status) String() string {
	switch s {
	case OK:
		return "rendben"
	case NotFound:
		return "nincs ilyen fájl vagy könyvtár"
	case Exists:
		return "már van ilyen nevű fájl vagy könyvtár"
	case NoSD:
		return "nincs tároló, vagy nincs benne SD kártya, pendrive"
	case TooBig:
		return "a fájl nem fér a TVC memóriájába"
	case IOError:
		return "a tároló hibát jelzett"
	case BadRequest:
		return "hibás kérés"
	case NotOpen:
		return "nincs nyitott fájl"
	case BadName:
		return "a név nem 8.3-as, vagy túl mély az útvonal"
	case Aborted:
		return "a TVC-n megszakították az átvitelt"
	case ReadOnly:
		return "a meghajtó csak olvasható"
	case NotSupported:
		return "ezen a tárolón nincs ilyen művelet (a TVCnet flash-en nincs könyvtár)"
	case Full:
		return "betelt a tároló"
	case Busy:
		return "a TVC éppen a TVCnet-tel beszél, próbáld újra később"
	}
	return fmt.Sprintf("ismeretlen állapot (%02Xh)", byte(s))
}

// StatusError: a TVC nem OK állapottal válaszolt. Az errors.As-szal lehet
// kiolvasni, ha a hívónak az állapot kell (pl. Exists után rákérdez).
type StatusError struct {
	Op     byte
	Status Status
	Detail []byte // IO_ERROR-nál a NanoSD állapotkódja
}

func (e *StatusError) Error() string {
	if e.Status == IOError && len(e.Detail) > 0 {
		return fmt.Sprintf("%s (a tároló kódja: %02Xh)", e.Status, e.Detail[0])
	}
	return e.Status.String()
}

// IsStatus megmondja, hogy az err egy adott állapotú StatusError-e.
func IsStatus(err error, s Status) bool {
	var se *StatusError
	return errors.As(err, &se) && se.Status == s
}

// Drive egy meghajtó a TVC-n (a HELLO-ból).
type Drive struct {
	ID    byte   // a DRIVE kérés azonosítója: 0 NanoSD, 1 USB, 2 PSRAM, 3 a TVC256k++ flash-e
	Flags byte   // DriveWritable, DriveDirs, DriveStripsCas, DriveReady
	Name  string // pl. "NanoSD", "USB"
	About string // a kártya leírása, pl. "NanoSD Arduino fw v0.32"
}

// A Drive.Flags bitjei.
const (
	DriveWritable  byte = 0x01
	DriveDirs      byte = 0x02
	DriveStripsCas byte = 0x04 // olvasáskor levágja a .CAS fejlécet
	DriveReady     byte = 0x80 // van benne adathordozó (SD kártya, pendrive)
)

// HelloInfo a HELLO válaszának adatai.
type HelloInfo struct {
	Version byte    // a TVC protokoll verziója
	MaxMsg  int     // a legnagyobb üzenet (LEN), a PCnet TVC-ben 1024
	Program string  // a PCnet TVC verziója
	CopyMax int     // a TVC helyi másolásának legnagyobb mérete (byte)
	Drives  []Drive // a TVC meghajtói; a kiválasztott a HELLO után az első
}

// Entry egy LIST bejegyzés.
type Entry struct {
	Name  string // 8.3 név, pl. "PROG.CAS"
	IsDir bool
	Size  uint32 // .CAS fájlnál a NanoSD a 128 byte-os fejlécet levonja
}

// Remote egy tároló a TVC oldalán, a PCnet protokoll műveleteivel. A
// *Conn (a PCnet TVC, a NanoSD kártya) és a flash.Client (a TVCnet saját
// flash-e, a weboldal API-ján) is ilyen; az xfer csomag ezen keresztül dolgozik.
type Remote interface {
	Pwd() (string, error)
	Cd(path string) error
	List() ([]Entry, error)
	Mkdir(path string) error
	Rmdir(path string) error
	Delete(path string) error
	ReadOpen(path string) (uint32, error)
	Read() ([]byte, error)
	ReadClose() (uint16, error)
	WriteOpen(path string, overwrite bool, size uint32) error
	MaxWrite() int
	Write(data []byte) error
	WriteClose() (uint16, error)
	// Copy a tárolón belül; TooBig vagy NotSupported: a PC-nek kell másolnia.
	Copy(src, dst string, overwrite bool) error
	// StripsCas: olvasáskor levágja-e a .CAS fájl 128 byte-os fejlécét (a
	// NanoSD igen, ezért a PC újraépíti).
	StripsCas() bool
	Bye() error
	Close() error
}

// Conn egy kapcsolat a PCnet TVC-hez.
type Conn struct {
	nc      net.Conn
	seq     byte
	Info    HelloInfo
	Drive   int // a kiválasztott meghajtó indexe az Info.Drives-ban (-1: nincs)
	Timeout time.Duration // egy válasz legfeljebb ennyi ideig várat magára
}

// Dial kapcsolódik a címhez (gép:port), és elküldi a HELLO-t.
//
// A TVC csak akkor fogad kapcsolatot, ha a PCnet TVC fut, és éppen LISTEN-nel
// vár. Egy előző kapcsolat bontása után a TVC-nek kell egy kis idő, amíg újra
// LISTEN-t küld; addig a kapcsolat vagy elutasítva van, vagy a TVCnet azonnal
// bontja (ha szerinte még az előző kliens van kapcsolódva). Ezért a Dial
// a wait idő végéig újrapróbálja.
func Dial(addr string, wait time.Duration) (*Conn, error) {
	deadline := time.Now().Add(wait)
	for {
		c, err := dialOnce(addr)
		if err == nil {
			return c, nil
		}
		// Csak a kapcsolódás hibáját és az azonnali bontást érdemes újrapróbálni;
		// egy hibás HELLO válasz (pl. más protokoll verzió) nem javul meg magától.
		var oe *net.OpError
		retry := errors.As(err, &oe) || errors.Is(err, ErrClosed)
		if !retry || time.Now().After(deadline) {
			return nil, err
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// ErrClosed: a TVC (vagy a TVCnet) bontotta a kapcsolatot.
var ErrClosed = errors.New("a TVC bontotta a kapcsolatot")

func dialOnce(addr string) (*Conn, error) {
	nc, err := net.DialTimeout("tcp", addr, 3*time.Second)
	if err != nil {
		return nil, err
	}
	c := &Conn{nc: nc, Timeout: 120 * time.Second}
	if err := c.hello(); err != nil {
		nc.Close()
		return nil, err
	}
	return c, nil
}

// Close bontja a kapcsolatot (BYE nélkül).
func (c *Conn) Close() error {
	return c.nc.Close()
}

// StripsCas: a kiválasztott meghajtó olvasáskor levágja-e a .CAS fejlécet
// (a NanoSD és a TVC256k++ igen).
func (c *Conn) StripsCas() bool {
	if d := c.Current(); d != nil {
		return d.Flags&DriveStripsCas != 0
	}
	return true
}

// Current a kiválasztott meghajtó (nil: a TVC-n nincs tároló).
func (c *Conn) Current() *Drive {
	if c.Drive < 0 || c.Drive >= len(c.Info.Drives) {
		return nil
	}
	return &c.Info.Drives[c.Drive]
}

// SelectDrive a TVC egy meghajtóját választja (az Info.Drives indexe).
func (c *Conn) SelectDrive(i int) error {
	if i < 0 || i >= len(c.Info.Drives) {
		return &StatusError{Op: OpDrive, Status: NotFound}
	}
	if c.Info.Version >= 2 {
		if _, err := c.call(OpDrive, []byte{c.Info.Drives[i].ID}); err != nil {
			return err
		}
	}
	c.Drive = i
	return nil
}

// ConnError: hálózati vagy protokollhiba; a kapcsolatot már nem érdemes
// használni (a TUI ilyenkor újrakapcsolódást ajánl).
type ConnError struct{ Err error }

func (e *ConnError) Error() string { return e.Err.Error() }
func (e *ConnError) Unwrap() error { return e.Err }

// Request egy kérés és a válasza: az állapot és a válasz adata. Hálózati vagy
// protokollhiba esetén err != nil (*ConnError).
func (c *Conn) Request(op byte, data []byte) (Status, []byte, error) {
	st, d, err := c.request(op, data)
	if err != nil {
		err = &ConnError{err}
	}
	return st, d, err
}

func (c *Conn) request(op byte, data []byte) (Status, []byte, error) {
	if len(data)+2 > 0xFFFF {
		return 0, nil, fmt.Errorf("túl hosszú kérés (%d byte)", len(data))
	}
	c.seq++
	msg := make([]byte, 4, 4+len(data))
	binary.LittleEndian.PutUint16(msg, uint16(2+len(data)))
	msg[2] = op
	msg[3] = c.seq
	msg = append(msg, data...)
	c.nc.SetDeadline(time.Now().Add(c.Timeout))
	if _, err := c.nc.Write(msg); err != nil {
		return 0, nil, fmt.Errorf("küldés: %w", err)
	}

	var head [2]byte
	if _, err := io.ReadFull(c.nc, head[:]); err != nil {
		return 0, nil, readErr(err)
	}
	n := int(binary.LittleEndian.Uint16(head[:]))
	body := make([]byte, n)
	if _, err := io.ReadFull(c.nc, body); err != nil {
		return 0, nil, readErr(err)
	}
	if n < 3 {
		return 0, nil, fmt.Errorf("túl rövid válasz (%d byte)", n)
	}
	// A TVC a túl hosszú kérésre OP = 80h, SEQ = 0 válasszal felel.
	if body[0] != op|0x80 || body[1] != c.seq {
		return Status(body[2]), nil, fmt.Errorf("váratlan válasz: OP %02Xh, SEQ %d (a kérés: %02Xh, %d)",
			body[0], body[1], op, c.seq)
	}
	return Status(body[2]), body[3:], nil
}

func readErr(err error) error {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return ErrClosed
	}
	return fmt.Errorf("fogadás: %w", err)
}

// call egy kérés; nem OK állapotnál *StatusError hibát ad.
func (c *Conn) call(op byte, data []byte) ([]byte, error) {
	st, d, err := c.Request(op, data)
	if err != nil {
		return nil, err
	}
	if st != OK {
		return d, &StatusError{Op: op, Status: st, Detail: d}
	}
	return d, nil
}

// Text egy szöveg a protokollban: hossz byte + a karakterek, lezáró 0 nélkül.
func Text(s string) []byte {
	return append([]byte{byte(len(s))}, s...)
}

// readText kiolvas egy szöveget a d elejéről; a maradékot is visszaadja.
func readText(d []byte) (string, []byte, error) {
	if len(d) < 1 || len(d) < 1+int(d[0]) {
		return "", nil, errors.New("csonka szöveg a válaszban")
	}
	n := int(d[0])
	return string(d[1 : 1+n]), d[1+n:], nil
}

func (c *Conn) hello() error {
	d, err := c.call(OpHello, []byte{Version})
	if err != nil {
		return err
	}
	short := errors.New("csonka HELLO válasz")
	if len(d) < 3 {
		return short
	}
	info := HelloInfo{Version: d[0], MaxMsg: int(binary.LittleEndian.Uint16(d[1:]))}
	rest := d[3:]
	if info.Program, rest, err = readText(rest); err != nil {
		return err
	}
	switch info.Version {
	case 1:
		// SD (1), NanoSD verzió (szöveg), másolás max (2): egy meghajtó, a NanoSD
		if len(rest) < 1 {
			return short
		}
		drv := Drive{ID: 0, Name: "NanoSD", Flags: DriveWritable | DriveDirs | DriveStripsCas}
		if rest[0] != 0 {
			drv.Flags |= DriveReady
		}
		if drv.About, rest, err = readText(rest[1:]); err != nil {
			return err
		}
		if len(rest) < 2 {
			return short
		}
		info.CopyMax = int(binary.LittleEndian.Uint16(rest))
		if drv.About != "" {
			info.Drives = []Drive{drv}
		}
	case 2:
		// másolás max (2), a meghajtók száma (1), meghajtónként: azonosító,
		// tulajdonságok, név (szöveg), leírás (szöveg)
		if len(rest) < 3 {
			return short
		}
		info.CopyMax = int(binary.LittleEndian.Uint16(rest))
		n := int(rest[2])
		rest = rest[3:]
		for k := 0; k < n; k++ {
			if len(rest) < 2 {
				return short
			}
			drv := Drive{ID: rest[0], Flags: rest[1]}
			if drv.Name, rest, err = readText(rest[2:]); err != nil {
				return err
			}
			if drv.About, rest, err = readText(rest); err != nil {
				return err
			}
			info.Drives = append(info.Drives, drv)
		}
	default:
		return fmt.Errorf("a PCnet TVC protokoll verziója %d, ez a kliens az 1-est és a 2-est ismeri", info.Version)
	}
	if info.MaxMsg < 64 {
		return fmt.Errorf("túl kicsi MAXMSG a HELLO-ban: %d", info.MaxMsg)
	}
	c.Info = info
	// A HELLO után a TVC az első meghajtón áll.
	c.Drive = -1
	if len(info.Drives) > 0 {
		c.Drive = 0
	}
	return nil
}

// Bye elköszön; utána a hívó bontja a kapcsolatot (Close).
func (c *Conn) Bye() error {
	_, err := c.call(OpBye, nil)
	return err
}

// Pwd a TVC aktuális könyvtára, pl. "/GAMES/" (a NanoSD '/'-rel zárja).
func (c *Conn) Pwd() (string, error) {
	d, err := c.call(OpPwd, nil)
	if err != nil {
		return "", err
	}
	s, _, err := readText(d)
	return s, err
}

// Cd könyvtárváltás (abszolút vagy relatív útvonal).
func (c *Conn) Cd(path string) error {
	_, err := c.call(OpCd, Text(path))
	return err
}

// List az aktuális könyvtár minden bejegyzése, az összes lapot végigkérve.
// A "." és ".." bejegyzéseket kihagyja.
func (c *Conn) List() ([]Entry, error) {
	var out []Entry
	mode := byte(0)
	for {
		d, err := c.call(OpList, []byte{mode})
		if err != nil {
			return out, err
		}
		if len(d) < 2 || len(d) < 2+17*int(d[0]) {
			return out, errors.New("csonka LIST válasz")
		}
		count := int(d[0])
		for k := 0; k < count; k++ {
			e := d[1+17*k : 18+17*k]
			name := trimRight(string(e[:12]))
			if name == "." || name == ".." || name == "" {
				continue
			}
			out = append(out, Entry{Name: name, IsDir: e[12] == 0, Size: binary.LittleEndian.Uint32(e[13:])})
		}
		if d[1+17*count] == 0 {
			return out, nil
		}
		mode = 1
	}
}

func trimRight(s string) string {
	for len(s) > 0 && (s[len(s)-1] == ' ' || s[len(s)-1] == 0) {
		s = s[:len(s)-1]
	}
	return s
}

// Mkdir könyvtár létrehozása (a hiányzó szülőkkel együtt).
func (c *Conn) Mkdir(path string) error {
	_, err := c.call(OpMkdir, Text(path))
	return err
}

// Rmdir egy üres könyvtár törlése.
func (c *Conn) Rmdir(path string) error {
	_, err := c.call(OpRmdir, Text(path))
	return err
}

// Delete egy fájl törlése.
func (c *Conn) Delete(path string) error {
	_, err := c.call(OpDelete, Text(path))
	return err
}

// ReadOpen megnyit egy fájlt olvasásra; a méretet adja (.CAS-nál fejléc nélkül).
func (c *Conn) ReadOpen(path string) (uint32, error) {
	d, err := c.call(OpReadOpen, Text(path))
	if err != nil {
		return 0, err
	}
	if len(d) < 4 {
		return 0, errors.New("csonka READ_OPEN válasz")
	}
	return binary.LittleEndian.Uint32(d), nil
}

// Read a következő darab; üres darab: a fájl vége.
func (c *Conn) Read() ([]byte, error) {
	return c.call(OpRead, nil)
}

// ReadClose lezárja az olvasott fájlt; a TVC által olvasott byte-ok CRC-jét adja.
func (c *Conn) ReadClose() (uint16, error) {
	return c.crcReply(OpReadClose)
}

// WriteOpen létrehoz egy fájlt írásra. Overwrite nélkül egy létező fájlnál
// Exists állapotú hibát ad. A size a teljes méret (a TVC folyamatjelzőjéhez).
func (c *Conn) WriteOpen(path string, overwrite bool, size uint32) error {
	d := Text(path)
	if overwrite {
		d = append(d, 1)
	} else {
		d = append(d, 0)
	}
	d = binary.LittleEndian.AppendUint32(d, size)
	_, err := c.call(OpWriteOpen, d)
	return err
}

// MaxWrite egy WRITE kérés legnagyobb adata: MAXMSG - 2 (OP és SEQ).
func (c *Conn) MaxWrite() int {
	return c.Info.MaxMsg - 2
}

// Write adat írása a nyitott fájlba (legfeljebb MaxWrite byte).
func (c *Conn) Write(data []byte) error {
	_, err := c.call(OpWrite, data)
	return err
}

// WriteClose lezárja az írt fájlt; a TVC által kiírt byte-ok CRC-jét adja.
func (c *Conn) WriteClose() (uint16, error) {
	return c.crcReply(OpWriteClose)
}

func (c *Conn) crcReply(op byte) (uint16, error) {
	d, err := c.call(op, nil)
	if err != nil {
		return 0, err
	}
	if len(d) < 2 {
		return 0, errors.New("csonka CRC válasz")
	}
	return binary.LittleEndian.Uint16(d), nil
}

// Copy másolás a kártyán belül, a TVC memóriáján keresztül. Ha a fájl nem fér
// el, TooBig állapotú hibát ad; ilyenkor a PC-nek kell másolnia.
func (c *Conn) Copy(src, dst string, overwrite bool) error {
	d := append(Text(src), Text(dst)...)
	if overwrite {
		d = append(d, 1)
	} else {
		d = append(d, 0)
	}
	_, err := c.call(OpCopy, d)
	return err
}
