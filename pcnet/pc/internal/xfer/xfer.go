// SPDX-License-Identifier: GPL-3.0-or-later

// Package xfer a PCnet összetett műveletei: feltöltés, letöltés, másolás és
// áthelyezés a kártyán, könyvtárak bejárása. A parancssor és a TUI is ezt
// használja; a felhasználóval visszahívásokon (Ask, Progress, Notice,
// Canceled) keresztül beszél, így maga nem tud a képernyőről.
//
// Útvonalak: a csomag belül mindig abszolút, nagybetűs, '/'-re nem végződő
// útvonalakkal dolgozik ("/", "/GAMES", "/GAMES/PROG.CAS"). A TVC-nek viszont
// lehetőleg rövid, az aktuális könyvtárához képest relatív nevet küld, mert
// a TVC egy útvonalat legfeljebb 63 karakterig fogad el, és 8 szint
// 8.3-as nevekkel ennél hosszabb is lehet. Ezért a műveletek előtt a TVC-t
// a célkönyvtárba lépteti (CD), és csak a nevet küldi.
package xfer

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/Deybacsi/tvcnet-tools/pcnet/pc/internal/names"
	"github.com/Deybacsi/tvcnet-tools/pcnet/pc/internal/proto"
)

// Answer a felülírás kérdésére adott válasz.
type Answer int

const (
	Yes  Answer = iota // ezt az egyet felülírja
	No                 // ezt az egyet kihagyja
	All                // ezt és a többit is felülírja kérdés nélkül
	None               // ezt és a többit is kihagyja kérdés nélkül
)

// Progress egy átvitel állapota a folyamatjelzőhöz.
type Progress struct {
	Op    string // "Feltöltés", "Letöltés", "Másolás"
	Name  string // a fájl neve
	Done  int64  // eddig átvitt byte-ok
	Total int64  // a teljes méret (0: ismeretlen)
}

var (
	// ErrCanceled: a felhasználó a PC-n megszakította a műveletet.
	ErrCanceled = errors.New("megszakítva")
	// ErrSkipped: a cél már létezett, és a felhasználó nem kérte a felülírását.
	ErrSkipped = errors.New("kihagyva, mert már létezik")
	// ErrCRC: a TVC által számolt CRC nem egyezik a PC-ével.
	ErrCRC = errors.New("a CRC nem egyezik, az átvitel hibás")
)

// Session egy kapcsolat és a hozzá tartozó beállítások, visszahívások.
type Session struct {
	C proto.Remote

	// Overwrite = true: minden létező célt kérdés nélkül felülír (-f).
	Overwrite bool
	// Ask megkérdezi, felülírható-e a cél. nil: nem lehet kérdezni (szkript),
	// ilyenkor a létező cél kimarad.
	Ask func(target string) Answer
	// Progress (ha nem nil) az átvitel állapotát kapja, darabonként.
	Progress func(Progress)
	// Notice (ha nem nil) a tájékoztató üzeneteket kapja (pl. névjavaslat).
	Notice func(string)
	// Canceled (ha nem nil) két kérés között megkérdezi, megszakították-e.
	Canceled func() bool

	cwd     string // a TVC aktuális könyvtára (amennyire tudjuk)
	home    string // az aktuális könyvtár a munkamenet elején
	allAns  Answer // All vagy None, ha a felhasználó "mindet"-et válaszolt; különben Yes
	Skipped int    // a kihagyott célok száma
}

// New egy munkamenet a tárolóhoz; megjegyzi a TVC aktuális könyvtárát.
func New(c proto.Remote) (*Session, error) {
	s := &Session{C: c, allAns: Yes}
	p, err := c.Pwd()
	// Kártya nélkül (NO_SD) a kapcsolat megmarad, a gyökérből indulunk; a
	// fájlműveletek majd ugyanezt a hibát kapják.
	if proto.IsStatus(err, proto.NoSD) {
		p, err = "/", nil
	}
	if err != nil {
		return nil, err
	}
	s.cwd = Clean(p)
	s.home = s.cwd
	return s, nil
}

// Resync újra lekérdezi a TVC aktuális könyvtárát (meghajtóváltás után).
func (s *Session) Resync() error {
	p, err := s.C.Pwd()
	if proto.IsStatus(err, proto.NoSD) {
		p, err = "/", nil
	}
	if err != nil {
		return err
	}
	s.cwd = Clean(p)
	s.home = s.cwd
	return nil
}

// ResetAnswers a "mindet" válaszokat felejti el (a TUI minden művelet előtt).
func (s *Session) ResetAnswers() {
	s.allAns = Yes
	s.Skipped = 0
}

// Cwd a TVC aktuális könyvtára.
func (s *Session) Cwd() string { return s.cwd }

// Restore visszalépteti a TVC-t a munkamenet elején érvényes könyvtárba.
func (s *Session) Restore() error {
	return s.Cd(s.home)
}

// Clean egy abszolút útvonal egységes alakja: nagybetűs, a "." és ".."
// részek feloldva, a végén nincs '/' (kivéve a gyökeret).
func Clean(p string) string {
	return path.Clean("/" + names.Upper(p))
}

// Abs egy (az aktuális könyvtárhoz képest relatív vagy abszolút) útvonal
// abszolút alakja.
func (s *Session) Abs(p string) string {
	if strings.HasPrefix(p, "/") {
		return Clean(p)
	}
	return Clean(s.cwd + "/" + p)
}

// Join egy könyvtár és egy név.
func Join(dir, name string) string {
	return path.Join(dir, names.Upper(name))
}

// rel a TVC-nek küldendő név: az aktuális könyvtárhoz képest relatív, ha az
// alatta van, különben abszolút.
func (s *Session) rel(abs string) string {
	if s.cwd == "/" {
		return strings.TrimPrefix(abs, "/")
	}
	if strings.HasPrefix(abs, s.cwd+"/") {
		return abs[len(s.cwd)+1:]
	}
	return abs
}

// Cd a TVC-t az abszolút könyvtárba lépteti (ha még nincs ott).
func (s *Session) Cd(abs string) error {
	abs = Clean(abs)
	if abs == s.cwd {
		return nil
	}
	r := s.rel(abs)
	if r == "" {
		r = "/"
	}
	if len(r) <= names.MaxPath {
		if err := s.C.Cd(r); err != nil {
			return err
		}
	} else {
		// Túl hosszú útvonal: lépésenként a gyökértől.
		if err := s.C.Cd("/"); err != nil {
			return err
		}
		s.cwd = "/"
		for _, part := range strings.Split(strings.Trim(abs, "/"), "/") {
			if err := s.C.Cd(part); err != nil {
				return err
			}
			s.cwd = Join(s.cwd, part)
		}
	}
	s.cwd = abs
	return nil
}

// at a TVC-t az útvonal szülő könyvtárába lépteti, és a nevét adja.
func (s *Session) at(abs string) (string, error) {
	dir := path.Dir(abs)
	if err := s.Cd(dir); err != nil {
		return "", fmt.Errorf("%s: %w", dir, err)
	}
	return path.Base(abs), nil
}

// ListDir egy könyvtár bejegyzései.
func (s *Session) ListDir(abs string) ([]proto.Entry, error) {
	if err := s.Cd(abs); err != nil {
		return nil, err
	}
	return s.C.List()
}

// IsDir megmondja, hogy az útvonal egy létező könyvtár-e. A protokollban
// nincs külön lekérdezés, ezért egy CD próbával dönti el.
func (s *Session) IsDir(abs string) (bool, error) {
	abs = Clean(abs)
	if abs == "/" || abs == s.cwd {
		return true, nil
	}
	if names.CheckPath(abs, false) != nil {
		return false, nil
	}
	err := s.Cd(abs)
	if err == nil {
		return true, nil
	}
	if proto.IsStatus(err, proto.NotFound) || proto.IsStatus(err, proto.BadName) {
		return false, nil
	}
	return false, err
}

func (s *Session) notice(format string, a ...any) {
	if s.Notice != nil {
		s.Notice(fmt.Sprintf(format, a...))
	}
}

func (s *Session) progress(p Progress) {
	if s.Progress != nil {
		s.Progress(p)
	}
}

func (s *Session) canceled() bool {
	return s.Canceled != nil && s.Canceled()
}

// confirm megkérdezi, felülírható-e a cél; a "mindet" válaszokat megjegyzi.
func (s *Session) confirm(target string) bool {
	switch {
	case s.Overwrite || s.allAns == All:
		return true
	case s.allAns == None || s.Ask == nil:
		return false
	}
	switch s.Ask(target) {
	case Yes:
		return true
	case All:
		s.allAns = All
		return true
	case None:
		s.allAns = None
	}
	return false
}

func (s *Session) skip(target string) error {
	s.Skipped++
	s.notice("%s: %v", target, ErrSkipped)
	return ErrSkipped
}

// overwriteNow: kérdés nélkül felülírunk-e (a -f, vagy egy korábbi "mindet").
func (s *Session) overwriteNow() bool {
	return s.Overwrite || s.allAns == All
}

// ---------------------------------------------------------------------------
// Egy fájl
// ---------------------------------------------------------------------------

// PutFile feltölt egy PC-s fájlt a kártyára, a dst abszolút útvonalra.
func (s *Session) PutFile(local, dst string) error {
	data, err := os.ReadFile(local)
	if err != nil {
		return err
	}
	return s.putData(data, dst, "Feltöltés", false)
}

// putData a data-t a kártyára írja: WRITE_OPEN, WRITE-ok, WRITE_CLOSE és a
// CRC összevetése. Hibás CRC-nél, PC-s megszakításnál és a TVC-n leütött
// ESC-nél (ABORTED) a félkész fájlt törli. force = true: kérdés nélkül
// felülír.
func (s *Session) putData(data []byte, dst, op string, force bool) error {
	dst = Clean(dst)
	if err := names.CheckPath(dst, true); err != nil {
		return err
	}
	name, err := s.at(dst)
	if err != nil {
		return err
	}
	err = s.C.WriteOpen(name, force || s.overwriteNow(), uint32(len(data)))
	if proto.IsStatus(err, proto.Exists) {
		if !s.confirm(dst) {
			return s.skip(dst)
		}
		err = s.C.WriteOpen(name, true, uint32(len(data)))
	}
	if err != nil {
		return fmt.Errorf("%s: %w", dst, err)
	}

	// A félkész fájl eltávolítása; a hibát itt már nem jelezzük, az eredeti a fontos.
	removePartial := func() { s.C.Delete(name) }

	step := s.C.MaxWrite()
	s.progress(Progress{Op: op, Name: dst, Total: int64(len(data))})
	for i := 0; i < len(data); i += step {
		if s.canceled() {
			s.C.WriteClose()
			removePartial()
			return ErrCanceled
		}
		end := min(i+step, len(data))
		if err := s.C.Write(data[i:end]); err != nil {
			if proto.IsStatus(err, proto.Aborted) {
				removePartial()
			}
			return fmt.Errorf("%s: %w", dst, err)
		}
		s.progress(Progress{Op: op, Name: dst, Done: int64(end), Total: int64(len(data))})
	}
	crc, err := s.C.WriteClose()
	if err != nil {
		if proto.IsStatus(err, proto.Aborted) {
			removePartial()
		}
		return fmt.Errorf("%s: %w", dst, err)
	}
	if crc != proto.CRC16(data) {
		removePartial()
		return fmt.Errorf("%s: %w (TVC: %04Xh, PC: %04Xh)", dst, ErrCRC, crc, proto.CRC16(data))
	}
	return nil
}

// readAll beolvas egy fájlt a kártyáról a memóriába, CRC ellenőrzéssel. Egy
// .CAS fájl elé újraépíti a fejlécet, amit a NanoSD olvasáskor levág.
func (s *Session) readAll(src, op string) ([]byte, error) {
	src = Clean(src)
	name, err := s.at(src)
	if err != nil {
		return nil, err
	}
	size, err := s.C.ReadOpen(name)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", src, err)
	}
	data := make([]byte, 0, size)
	s.progress(Progress{Op: op, Name: src, Total: int64(size)})
	for {
		if s.canceled() {
			s.C.ReadClose()
			return nil, ErrCanceled
		}
		chunk, err := s.C.Read()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", src, err)
		}
		if len(chunk) == 0 {
			break
		}
		data = append(data, chunk...)
		s.progress(Progress{Op: op, Name: src, Done: int64(len(data)), Total: int64(size)})
	}
	crc, err := s.C.ReadClose()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", src, err)
	}
	if crc != proto.CRC16(data) {
		return nil, fmt.Errorf("%s: %w (TVC: %04Xh, PC: %04Xh)", src, ErrCRC, crc, proto.CRC16(data))
	}
	if proto.IsCas(src) && s.C.StripsCas() {
		data = proto.WithCasHeader(data)
	}
	return data, nil
}

// GetFile letölt egy fájlt a kártyáról a local PC-s útvonalra. Előbb egy
// ideiglenes fájlba ír ugyanabba a mappába, és csak egyező CRC után nevezi
// át, így egy félbeszakadt letöltés nem rontja el a meglévő fájlt.
func (s *Session) GetFile(src, local string) error {
	if _, err := os.Stat(local); err == nil {
		if !(s.overwriteNow() || s.confirm(local)) {
			return s.skip(local)
		}
	}
	data, err := s.readAll(src, "Letöltés")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(local), ".pcnet-*.tmp")
	if err != nil {
		return err
	}
	_, err = tmp.Write(data)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), local)
	}
	if err != nil {
		os.Remove(tmp.Name())
	}
	return err
}

// CopyFile másol a kártyán belül. Előbb a TVC-t kéri (COPY); ha a fájl nem
// fér a TVC memóriájába (TOO_BIG), a PC tölti le és vissza. A .CAS fejlécét
// mindkét út ugyanúgy építi újra.
func (s *Session) CopyFile(src, dst string) error {
	src, dst = Clean(src), Clean(dst)
	if src == dst {
		return fmt.Errorf("%s: a forrás és a cél ugyanaz", src)
	}
	if err := names.CheckPath(dst, true); err != nil {
		return err
	}
	name, err := s.at(dst)
	if err != nil {
		return err
	}
	srcRel := s.rel(src)
	s.progress(Progress{Op: "Másolás (TVC)", Name: src + " -> " + dst})
	force := s.overwriteNow()
	err = s.C.Copy(srcRel, name, force)
	if proto.IsStatus(err, proto.Exists) {
		if !s.confirm(dst) {
			return s.skip(dst)
		}
		// A felhasználó egyszer már igent mondott: a PC oldali út se kérdezzen újra.
		force = true
		err = s.C.Copy(srcRel, name, true)
	}
	if proto.IsStatus(err, proto.TooBig) || proto.IsStatus(err, proto.NotSupported) {
		if proto.IsStatus(err, proto.TooBig) {
			s.notice("%s: nem fér a TVC memóriájába, a PC másolja", src)
		}
		data, err := s.readAll(src, "Másolás (le)")
		if err != nil {
			return err
		}
		return s.putData(data, dst, "Másolás (fel)", force)
	}
	if err != nil {
		return fmt.Errorf("%s -> %s: %w", src, dst, err)
	}
	return nil
}

// MoveFile áthelyez (vagy átnevez) a kártyán belül: másolás, és a forrás
// törlése csak sikeres másolás után. Ha a forrás és a cél ugyanaz, nem
// csinál semmit.
func (s *Session) MoveFile(src, dst string) error {
	src, dst = Clean(src), Clean(dst)
	if src == dst {
		return nil
	}
	if err := s.CopyFile(src, dst); err != nil {
		return err
	}
	return s.Delete(src)
}

// Delete egy fájl törlése a kártyáról.
func (s *Session) Delete(abs string) error {
	name, err := s.at(Clean(abs))
	if err != nil {
		return err
	}
	if err := s.C.Delete(name); err != nil {
		return fmt.Errorf("%s: %w", abs, err)
	}
	return nil
}

// Mkdir könyvtár létrehozása a hiányzó szülőkkel együtt (a NanoSD így
// működik); ha már van, az nem hiba (existOK = true). A szülőbe itt nem
// léphetünk be előre (at), mert lehet, hogy az is még csak most jön létre.
func (s *Session) Mkdir(abs string, existOK bool) error {
	abs = Clean(abs)
	if err := names.CheckPath(abs, false); err != nil {
		return err
	}
	name := s.rel(abs)
	if len(name) > names.MaxPath {
		var err error
		if name, err = s.at(abs); err != nil {
			return err
		}
	}
	err := s.C.Mkdir(name)
	if existOK && proto.IsStatus(err, proto.Exists) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("%s: %w", abs, err)
	}
	return nil
}

// Rmdir egy üres könyvtár törlése.
func (s *Session) Rmdir(abs string) error {
	name, err := s.at(Clean(abs))
	if err != nil {
		return err
	}
	if err := s.C.Rmdir(name); err != nil {
		return fmt.Errorf("%s: %w", abs, err)
	}
	return nil
}
