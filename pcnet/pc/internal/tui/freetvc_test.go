// SPDX-License-Identifier: GPL-3.0-or-later

package tui

// A TUI tesztje egy futó PCnet TVC ellen (freeTVC-ben, a tests/run_tests.sh
// indítja). A felület a tcell szimulált képernyőjén fut: a teszt billentyűket
// küld, a képernyő szövegét olvassa és fájlba menti, a kártya mappájában
// pedig ellenőrzi az eredményt.
//
// Környezeti változók (ha a PCNET_TEST_ADDR nincs megadva, a teszt kimarad):
//
//	PCNET_TEST_ADDR  a PCnet címe, pl. 127.0.0.1:6464
//	PCNET_TEST_SD    a freeTVC NanoSD mappája (a kártya)
//	PCNET_TEST_OUT   ide kerülnek a képernyők szövegei (pcnet_tui_*.txt)

import (
	"bytes"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
)

type tuiTest struct {
	t      *testing.T
	screen tcell.SimulationScreen
	a      *app
	out    string
	sd     string
}

// text a szimulált képernyő tartalma soronként.
func (tt *tuiTest) text() string {
	cells, w, h := tt.screen.GetContents()
	var b strings.Builder
	for y := 0; y < h; y++ {
		var line strings.Builder
		for x := 0; x < w; x++ {
			r := cells[y*w+x].Runes
			if len(r) == 0 {
				line.WriteByte(' ')
			} else {
				line.WriteString(string(r))
			}
		}
		b.WriteString(strings.TrimRight(line.String(), " ") + "\n")
	}
	return b.String()
}

// waitFor megvárja, hogy a szöveg megjelenjen a képernyőn.
func (tt *tuiTest) waitFor(s string) {
	tt.t.Helper()
	deadline := time.Now().Add(90 * time.Second)
	for !strings.Contains(tt.text(), s) {
		if time.Now().After(deadline) {
			tt.dump("hiba")
			tt.t.Fatalf("nem jelent meg: %q\n%s", s, tt.text())
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (tt *tuiTest) dump(name string) {
	path := filepath.Join(tt.out, "pcnet_tui_"+name+".txt")
	if err := os.WriteFile(path, []byte(tt.text()), 0o644); err != nil {
		tt.t.Error(err)
	}
	if err := os.WriteFile(filepath.Join(tt.out, "pcnet_tui_"+name+".html"), []byte(tt.html()), 0o644); err != nil {
		tt.t.Error(err)
	}
}

// html a képernyő színesen, egy HTML táblázatként: ebből készül a
// képernyőkép (pl. firefox --headless --screenshot), hogy a színek is
// ellenőrizhetők legyenek.
func (tt *tuiTest) html() string {
	cells, w, h := tt.screen.GetContents()
	hex := func(c tcell.Color, def string) string {
		if c == tcell.ColorDefault {
			return def
		}
		return fmt.Sprintf("#%06x", c.TrueColor().Hex())
	}
	var b strings.Builder
	b.WriteString("<!DOCTYPE html><html><head><meta charset=\"utf-8\"><style>body{margin:0;background:#000}" +
		"pre{margin:0;font:16px/1.15 'DejaVu Sans Mono',monospace}</style></head><body><pre>")
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := cells[y*w+x]
			fg, bg, _ := c.Style.Decompose()
			r := " "
			if len(c.Runes) > 0 {
				r = string(c.Runes)
			}
			fmt.Fprintf(&b, "<span style=\"color:%s;background:%s\">%s</span>",
				hex(fg, "#c0c0c0"), hex(bg, "#000000"), html.EscapeString(r))
		}
		b.WriteString("\n")
	}
	b.WriteString("</pre></body></html>\n")
	return b.String()
}

func (tt *tuiTest) key(k tcell.Key) {
	tt.screen.InjectKey(k, 0, tcell.ModNone)
	time.Sleep(30 * time.Millisecond)
}

func (tt *tuiTest) typeText(s string) {
	for _, r := range s {
		tt.screen.InjectKey(tcell.KeyRune, r, tcell.ModNone)
	}
	time.Sleep(30 * time.Millisecond)
}

// gotoRow a kurzort a panel name nevű sorára viszi.
func (tt *tuiTest) gotoRow(p *panel, name string) {
	tt.t.Helper()
	row := -1
	tt.a.tv.QueueUpdate(func() {
		for i, it := range p.items {
			if it.name == name {
				row = i
			}
		}
	})
	if row < 0 {
		tt.t.Fatalf("nincs ilyen sor: %s\n%s", name, tt.text())
	}
	tt.a.tv.QueueUpdateDraw(func() { p.table.Select(row, 0) })
	time.Sleep(50 * time.Millisecond)
}

func (tt *tuiTest) wantFile(path string, want []byte) {
	tt.t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, want) {
		tt.t.Errorf("%s: %d byte, %v (kell: %d byte)", path, len(got), err, len(want))
	}
}

func TestFreeTVC(t *testing.T) {
	addr := os.Getenv("PCNET_TEST_ADDR")
	if addr == "" {
		t.Skip("nincs PCNET_TEST_ADDR (a tests/run_tests.sh adja meg)")
	}
	tt := &tuiTest{t: t, out: os.Getenv("PCNET_TEST_OUT"), sd: os.Getenv("PCNET_TEST_SD")}
	if tt.out == "" {
		tt.out = t.TempDir()
	}
	pcdir := t.TempDir()
	long := []byte("ékezetes, hosszú nevű fájl\n")
	small := bytes.Repeat([]byte{0x5A, 0xA5, 1, 2}, 700)
	big := bytes.Repeat([]byte("PCnet TUI folyamatjelző teszt. "), 600)
	os.WriteFile(filepath.Join(pcdir, "Hosszú fájlnév.txt"), long, 0o644)
	os.WriteFile(filepath.Join(pcdir, "KICSI.BIN"), small, 0o644)
	os.WriteFile(filepath.Join(pcdir, "NAGYOBB.BIN"), big, 0o644)

	tt.screen = tcell.NewSimulationScreen("UTF-8")
	ready := make(chan struct{})
	testHook = func(a *app) { tt.a = a; close(ready) }
	defer func() { testHook = nil }()
	done := make(chan error, 1)
	go func() {
		done <- Run(Options{Host: addr, StartDir: pcdir, Screen: tt.screen})
	}()
	<-ready
	// A szimulált képernyő a tview indulásakor kap méretet (Init); utána állítjuk.
	time.Sleep(200 * time.Millisecond)
	tt.screen.SetSize(80, 24)
	tt.a.tv.QueueUpdateDraw(func() {})

	tt.waitFor("Kapcsolódva")
	tt.dump("indulas")

	// Két fájl kijelölése a PC panelen, feltöltés (F5). A hosszú név 8.3-as
	// javaslatot kap: az űrlapon Enter a mezőn (tovább a gombra), Enter a gombon.
	tt.gotoRow(tt.a.pc, "Hosszú fájlnév.txt")
	tt.key(tcell.KeyInsert)
	tt.gotoRow(tt.a.pc, "KICSI.BIN")
	tt.key(tcell.KeyInsert)
	tt.key(tcell.KeyF5)
	tt.waitFor("HOSSZUFA.TXT")
	tt.dump("nevek")
	tt.key(tcell.KeyEnter)
	tt.key(tcell.KeyEnter)
	tt.waitFor("Másolás: 2 elem kész")
	tt.dump("feltoltes")
	tt.wantFile(filepath.Join(tt.sd, "HOSSZUFA.TXT"), long)
	tt.wantFile(filepath.Join(tt.sd, "KICSI.BIN"), small)

	// Nagyobb fájl feltöltése: közben a folyamatjelző (ha a teszt elkapja).
	tt.gotoRow(tt.a.pc, "NAGYOBB.BIN")
	tt.key(tcell.KeyF5)
	tt.waitFor("Másolás a TVC-re")
	tt.key(tcell.KeyEnter)
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		s := tt.text()
		if strings.Contains(s, "Feltöltés") && strings.Contains(s, "KB/s") {
			tt.dump("folyamat")
			break
		}
		if strings.Contains(s, "Másolás: 1 elem kész") {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	tt.waitFor("Másolás: 1 elem kész")
	tt.wantFile(filepath.Join(tt.sd, "NAGYOBB.BIN"), big)

	// TVC panel: átnevezés ('r').
	tt.key(tcell.KeyTab)
	tt.gotoRow(tt.a.tvc, "KICSI.BIN")
	tt.typeText("r")
	tt.waitFor("Új név: KICSI.BIN")
	tt.key(tcell.KeyCtrlU)
	tt.typeText("UJNEV.BIN")
	tt.key(tcell.KeyEnter)
	tt.waitFor("Átnevezés: 1 elem kész")
	tt.wantFile(filepath.Join(tt.sd, "UJNEV.BIN"), small)
	if _, err := os.Stat(filepath.Join(tt.sd, "KICSI.BIN")); err == nil {
		t.Error("a KICSI.BIN az átnevezés után is megvan")
	}

	// Letöltés (F5 a TVC panelen) a PC mappájába.
	tt.gotoRow(tt.a.tvc, "HOSSZUFA.TXT")
	tt.key(tcell.KeyF5)
	tt.waitFor("Másolás a PC-re")
	tt.key(tcell.KeyEnter)
	tt.waitFor("Másolás: 1 elem kész")
	tt.dump("letoltes")
	tt.wantFile(filepath.Join(pcdir, "HOSSZUFA.TXT"), long)

	// Törlés (F8) a kártyáról.
	tt.gotoRow(tt.a.tvc, "UJNEV.BIN")
	tt.key(tcell.KeyF8)
	tt.waitFor("Törlöm a TVC kártyájáról")
	tt.key(tcell.KeyEnter)
	tt.waitFor("Törlés: 1 elem kész")
	if _, err := os.Stat(filepath.Join(tt.sd, "UJNEV.BIN")); err == nil {
		t.Error("az UJNEV.BIN a törlés után is megvan")
	}

	// Újra letöltés: a PC-n már van ilyen, a kérdésre "Igen".
	os.WriteFile(filepath.Join(pcdir, "HOSSZUFA.TXT"), []byte("régi"), 0o644)
	tt.gotoRow(tt.a.tvc, "HOSSZUFA.TXT")
	tt.key(tcell.KeyF5)
	tt.waitFor("Másolás a PC-re")
	tt.key(tcell.KeyEnter)
	tt.waitFor("Felülírjam?")
	tt.dump("felulir")
	tt.key(tcell.KeyEnter)
	tt.waitFor("Másolás: 1 elem kész")
	tt.wantFile(filepath.Join(pcdir, "HOSSZUFA.TXT"), long)

	// Új könyvtár ('k') a kártyán, belépés, vissza.
	tt.typeText("k")
	tt.waitFor("Új könyvtár")
	tt.typeText("tuidir")
	tt.key(tcell.KeyEnter)
	tt.waitFor("Új könyvtár: 1 elem kész")
	if st, err := os.Stat(filepath.Join(tt.sd, "TUIDIR")); err != nil || !st.IsDir() {
		t.Error("a TUIDIR könyvtár nem jött létre")
	}
	tt.gotoRow(tt.a.tvc, "TUIDIR")
	tt.key(tcell.KeyEnter)
	tt.waitFor("NanoSD: /TUIDIR ")
	tt.dump("konyvtar")
	tt.key(tcell.KeyBackspace2)
	tt.waitFor("NanoSD: / ")

	// Kilépés ('q').
	tt.typeText("q")
	select {
	case err := <-done:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(10 * time.Second):
		t.Error("a 'q' után nem lépett ki")
	}
}
