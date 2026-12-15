// SPDX-License-Identifier: GPL-3.0-or-later

package xfer

// Könyvtárak bejárása. A protokollnak nincs könyvtár másolása vagy
// törlése: a PC járja be a könyvtárat, és fájlonként dolgozik (a protokoll
// leírás 4.4 fejezete). A LIST mindig a TVC aktuális könyvtárát listázza,
// ezért a bejárás a könyvtárba lép (ListDir).

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Deybacsi/tvcnet-tools/pcnet/pc/internal/names"
	"github.com/Deybacsi/tvcnet-tools/pcnet/pc/internal/proto"
)

// Taken egy könyvtár foglalt neveinek halmaza a névjavaslathoz. A javasolt
// neveket is hozzá kell adni, hogy egy műveleten belül két hosszú név ne
// kapja ugyanazt a rövid nevet.
type Taken map[string]bool

// TakenIn a kártya egy könyvtárának foglalt nevei.
func (s *Session) TakenIn(dir string) (Taken, error) {
	entries, err := s.ListDir(dir)
	if err != nil {
		return nil, err
	}
	t := Taken{}
	for _, e := range entries {
		t[e.Name] = true
	}
	return t, nil
}

// SuggestName egy PC-s név 8.3-as javaslata a taken könyvtárba; a választott
// nevet foglaltnak jelöli.
func SuggestName(pcName string, isDir bool, taken Taken) string {
	n := names.Suggest(pcName, isDir, func(c string) bool { return taken[c] })
	taken[n] = true
	return n
}

// skipErr: a kihagyás nem állítja meg a bejárást.
func skipErr(err error) error {
	if errors.Is(err, ErrSkipped) {
		return nil
	}
	return err
}

// PutTree feltölt egy PC-s könyvtárat a tartalmával a dstParent könyvtárba.
// A könyvtár neve 8.3-as javaslatot kap, ha kell.
func (s *Session) PutTree(localDir, dstParent string) error {
	taken, err := s.TakenIn(dstParent)
	if err != nil {
		return err
	}
	base := filepath.Base(localDir)
	name := SuggestName(base, true, taken)
	if name != names.Upper(base) {
		s.notice("%s -> %s", base, name)
	}
	return s.putInto(localDir, Join(dstParent, name))
}

// putInto a localDir tartalmát a dst könyvtárba tölti (létrehozza, ha nincs).
func (s *Session) putInto(localDir, dst string) error {
	if err := s.Mkdir(dst, true); err != nil {
		return err
	}
	entries, err := os.ReadDir(localDir)
	if err != nil {
		return err
	}
	taken, err := s.TakenIn(dst)
	if err != nil {
		return err
	}
	for _, e := range entries {
		local := filepath.Join(localDir, e.Name())
		name := SuggestName(e.Name(), e.IsDir(), taken)
		if name != names.Upper(e.Name()) {
			s.notice("%s -> %s", local, name)
		}
		target := Join(dst, name)
		if e.IsDir() {
			err = s.putInto(local, target)
		} else {
			err = skipErr(s.PutFile(local, target))
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// GetTree letölt egy könyvtárat a tartalmával: a src tartalma a local
// mappába kerül (létrehozza, ha nincs). A local tehát a másolat neve, nem a
// szülője; a src neve BaseName(src).
func (s *Session) GetTree(src, local string) error {
	src = Clean(src)
	if err := os.MkdirAll(local, 0o755); err != nil {
		return err
	}
	entries, err := s.ListDir(src)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.IsDir {
			err = s.GetTree(Join(src, e.Name), filepath.Join(local, e.Name))
		} else {
			err = skipErr(s.GetFile(Join(src, e.Name), filepath.Join(local, e.Name)))
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// BaseName egy kártyás útvonal utolsó része (a gyökérnél "SD").
func BaseName(abs string) string {
	abs = Clean(abs)
	if abs == "/" {
		return "SD"
	}
	return abs[strings.LastIndexByte(abs, '/')+1:]
}

// PutInto a localDir tartalmát a dst könyvtárba tölti (létrehozza, ha nincs).
func (s *Session) PutInto(localDir, dst string) error {
	return s.putInto(localDir, Clean(dst))
}

// RemoveTree egy könyvtár törlése a tartalmával.
func (s *Session) RemoveTree(abs string) error {
	abs = Clean(abs)
	if abs == "/" {
		return errors.New("a gyökérkönyvtár nem törölhető")
	}
	entries, err := s.ListDir(abs)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.IsDir {
			err = s.RemoveTree(Join(abs, e.Name))
		} else {
			err = s.Delete(Join(abs, e.Name))
		}
		if err != nil {
			return err
		}
	}
	// A törlés előtt a szülőbe lép (az at), mert az aktuális könyvtárat nem jó törölni.
	return s.Rmdir(abs)
}

// inside megmondja, hogy a b útvonal az a-n belül van-e (vagy ugyanaz).
func inside(b, a string) bool {
	return b == a || strings.HasPrefix(b, strings.TrimSuffix(a, "/")+"/")
}

// CopyTree egy könyvtár másolása a kártyán belül a dst könyvtárba (dst a
// másolat neve, nem a szülője).
func (s *Session) CopyTree(src, dst string) error {
	return s.walkCopy(Clean(src), Clean(dst), false)
}

// MoveTree egy könyvtár áthelyezése a kártyán belül: a tartalom egyenként,
// a végén a forrás könyvtár törlése, ha minden átkerült.
func (s *Session) MoveTree(src, dst string) error {
	return s.walkCopy(Clean(src), Clean(dst), true)
}

func (s *Session) walkCopy(src, dst string, move bool) error {
	if inside(dst, src) {
		return fmt.Errorf("%s: a cél (%s) a forráson belül van", src, dst)
	}
	if err := s.Mkdir(dst, true); err != nil {
		return err
	}
	entries, err := s.ListDir(src)
	if err != nil {
		return err
	}
	skippedBefore := s.Skipped
	for _, e := range entries {
		from, to := Join(src, e.Name), Join(dst, e.Name)
		switch {
		case e.IsDir:
			err = s.walkCopy(from, to, move)
		case move:
			err = skipErr(s.MoveFile(from, to))
		default:
			err = skipErr(s.CopyFile(from, to))
		}
		if err != nil {
			return err
		}
	}
	if move && s.Skipped == skippedBefore {
		return s.Rmdir(src)
	}
	return nil
}

// SortEntries könyvtárak előre, utána név szerint.
func SortEntries(e []proto.Entry) {
	sort.Slice(e, func(i, j int) bool {
		if e[i].IsDir != e[j].IsDir {
			return e[i].IsDir
		}
		return e[i].Name < e[j].Name
	})
}
