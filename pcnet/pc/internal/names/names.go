// SPDX-License-Identifier: GPL-3.0-or-later

// Package names a NanoSD 8.3-as neveinek ellenőrzése és a névjavaslat.
//
// A NanoSD (és a FAT fájlrendszer régi része) csak 8.3-as neveket ismer:
// legfeljebb 8 karakteres név, utána legfeljebb egy pont és 1-3 karakteres
// kiterjesztés. A PCnet TVC minden kapott nevet ellenőriz (BAD_NAME). A PC
// ugyanezekkel a szabályokkal küldés előtt is ellenőriz, így pontosabb
// hibaüzenetet tud adni, és a hosszú PC-s nevekhez rövid nevet javasol.
package names

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// MaxPath az útvonal legnagyobb hossza (a TVC puffere miatt).
const MaxPath = 63

// MaxDepth a NanoSD által kezelt legtöbb könyvtárszint.
const MaxDepth = 8

// badChars: ezek nem lehetnek egy 8.3-as névben (a '/' és a '.' külön számít).
const badChars = `"*+,:;<=>?[\]|`

// BadChar megmondja, hogy a karakter tiltott-e egy névben: vezérlőkarakter,
// szóköz, 7Fh vagy afölött, vagy a badChars egyike. Ugyanaz, mint a TVC
// isBadChar rutinja.
func BadChar(c byte) bool {
	return c <= 32 || c >= 127 || strings.IndexByte(badChars, c) >= 0
}

// Upper az ASCII kisbetűket nagybetűsíti, mint a TVC (a többi byte marad).
func Upper(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'a' && c <= 'z' {
			b[i] = c - 32
		}
	}
	return string(b)
}

// CheckComponent egy útvonal rész ellenőrzése: "." vagy "..", vagy egy 8.3-as
// név. A needExt = true kiterjesztést is kér (az írás célja).
func CheckComponent(c string, needExt bool) error {
	if c == "" {
		return errors.New("üres név")
	}
	if strings.Trim(c, ".") == "" {
		if len(c) > 2 {
			return fmt.Errorf("%q: csak a \".\" és a \"..\" állhat csupa pontból", c)
		}
		if needExt {
			return fmt.Errorf("%q: fájlnév kell kiterjesztéssel", c)
		}
		return nil
	}
	for i := 0; i < len(c); i++ {
		if BadChar(c[i]) && c[i] != '.' {
			return fmt.Errorf("%q: tiltott karakter: %q", c, c[i])
		}
	}
	name, ext, hasDot := strings.Cut(c, ".")
	switch {
	case strings.Contains(ext, "."):
		return fmt.Errorf("%q: legfeljebb egy pont lehet benne", c)
	case name == "":
		return fmt.Errorf("%q: a pont előtt név kell", c)
	case len(name) > 8:
		return fmt.Errorf("%q: a név legfeljebb 8 karakter", c)
	case len(ext) > 3:
		return fmt.Errorf("%q: a kiterjesztés legfeljebb 3 karakter", c)
	case hasDot && ext == "":
		return fmt.Errorf("%q: a pont után kiterjesztés kell", c)
	case needExt && !hasDot:
		// A NanoSD a pont nélküli névhez .CAS-t tenne, és más fájl jönne létre.
		return fmt.Errorf("%q: írásnál kiterjesztés kell (pl. .BIN)", c)
	}
	return nil
}

// CheckPath egy útvonal ellenőrzése a TVC szabályaival (a TVC a
// nagybetűsítés után ellenőriz, ezért itt is). A needExt = true az utolsó
// résznek kiterjesztést kér (a WRITE_OPEN célja és a COPY két neve).
func CheckPath(p string, needExt bool) error {
	p = Upper(p)
	if p == "" {
		return errors.New("üres útvonal")
	}
	if len(p) > MaxPath {
		return fmt.Errorf("%q: az útvonal legfeljebb %d karakter", p, MaxPath)
	}
	parts := strings.Split(p, "/")
	depth := 0
	last := -1
	for i, c := range parts {
		// Az üres rész (a "/" eleje, a "GAMES/" vége) nem hiba.
		if c == "" {
			continue
		}
		if err := CheckComponent(c, false); err != nil {
			return err
		}
		if strings.Trim(c, ".") != "" {
			depth++
		}
		last = i
	}
	if depth > MaxDepth {
		return fmt.Errorf("%q: legfeljebb %d könyvtárszint lehet", p, MaxDepth)
	}
	if needExt {
		// Mint a TVC-n: a szöveg utolsó részének kell kiterjesztés; a '/'-re
		// végződő útvonal utolsó része üres, az nem jó.
		if last != len(parts)-1 {
			return fmt.Errorf("%q: fájlnév kell a végén", p)
		}
		if err := CheckComponent(parts[last], true); err != nil {
			return err
		}
	}
	return nil
}

// accents: az ékezetes betűk ékezet nélkül (a magyarok és néhány gyakori más).
var accents = map[rune]string{
	'á': "A", 'é': "E", 'í': "I", 'ó': "O", 'ö': "O", 'ő': "O", 'ú': "U", 'ü': "U", 'ű': "U",
	'Á': "A", 'É': "E", 'Í': "I", 'Ó': "O", 'Ö': "O", 'Ő': "O", 'Ú': "U", 'Ü': "U", 'Ű': "U",
	'ä': "A", 'à': "A", 'â': "A", 'è': "E", 'ê': "E", 'ë': "E", 'î': "I", 'ô': "O", 'ù': "U",
	'û': "U", 'ç': "C", 'ñ': "N", 'ß': "SS",
	'Ä': "A", 'À': "A", 'Â': "A", 'È': "E", 'Ê': "E", 'Ë': "E", 'Î': "I", 'Ô': "O", 'Ù': "U",
	'Û': "U", 'Ç': "C", 'Ñ': "N",
}

// clean egy névrészt 8.3-ba illő karakterekre alakít: ékezet nélkül,
// nagybetűvel, a szóköz és a pont elhagyva, a többi tiltott karakter '_'.
func clean(s string) string {
	var b strings.Builder
	for _, r := range s {
		if a, ok := accents[r]; ok {
			b.WriteString(a)
			continue
		}
		if r == ' ' || r == '.' {
			continue
		}
		if r > 127 || BadChar(byte(r)) {
			b.WriteByte('_')
			continue
		}
		b.WriteRune(r)
	}
	return Upper(b.String())
}

// Suggest egy PC-s név 8.3-as javaslata feltöltéshez.
//
//   - Ha a név (nagybetűvel) eleve jó, az marad, akkor is, ha már van ilyen
//     (akkor a felülírás kérdése jön).
//   - Különben: a név az utolsó pont előtti rész első 8 karaktere, a
//     kiterjesztés az utolsó pont utáni rész első 3 karaktere, ékezet nélkül,
//     nagybetűvel; a szóköz és a kezdő pont elmarad, a többi tiltott vagy nem
//     ASCII karakter '_'.
//   - Egy kiterjesztés nélküli fájl .BIN-t kap (a TVC írásnál kiterjesztést kér).
//     A könyvtárnak nem kell kiterjesztés.
//   - Ha a rövid név foglalt (taken), a név vége ~1, ~2, ... lesz, a név
//     továbbra is legfeljebb 8 karakter (HOSSZU~1.TXT), mint a Windowson.
func Suggest(pcName string, isDir bool, taken func(string) bool) string {
	up := Upper(pcName)
	if CheckComponent(up, !isDir) == nil && strings.Trim(up, ".") != "" {
		return up
	}
	s := strings.TrimLeft(strings.TrimSpace(pcName), ". ")
	base, ext := s, ""
	if i := strings.LastIndexByte(s, '.'); i >= 0 {
		base, ext = s[:i], s[i+1:]
	}
	base, ext = clean(base), clean(ext)
	if base == "" {
		base = "NEVTELEN"
	}
	if len(base) > 8 {
		base = base[:8]
	}
	if len(ext) > 3 {
		ext = ext[:3]
	}
	if ext == "" && !isDir {
		ext = "BIN"
	}
	join := func(b string) string {
		if ext == "" {
			return b
		}
		return b + "." + ext
	}
	name := join(base)
	for n := 1; taken != nil && taken(name); n++ {
		suffix := "~" + strconv.Itoa(n)
		b := base
		if len(b) > 8-len(suffix) {
			b = b[:8-len(suffix)]
		}
		name = join(b + suffix)
	}
	return name
}
