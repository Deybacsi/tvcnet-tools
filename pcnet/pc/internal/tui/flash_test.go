// SPDX-License-Identifier: GPL-3.0-or-later

package tui

// A TUI a TVCnet flash-ével: a PCnet TVC nem fut (a kapcsolódás nem sikerül),
// a kérdésre a "TVCnet flash" gomb, utána feltöltés, törlés és a
// meghajtóválasztó. A TVCnet weboldalát egy helyi HTTP szerver utánozza
// (a firmware web_ui.cpp-jének fájl API-ja). A képernyők (ha a
// PCNET_TEST_OUT meg van adva): pcnet_tui_flash_*.txt és .html.

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
)

type memFlash struct {
	mu    sync.Mutex
	files map[string][]byte
}

func (f *memFlash) get(name string) []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.files[name]
}

func (f *memFlash) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	name := r.URL.Query().Get("name")
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/api/files":
		type file struct {
			N string `json:"n"`
			S int    `json:"s"`
		}
		list := []file{}
		used := 0
		for n, d := range f.files {
			list = append(list, file{n, len(d)})
			used += len(d)
		}
		sort.Slice(list, func(i, j int) bool { return list[i].N < list[j].N })
		json.NewEncoder(w).Encode(map[string]any{"ok": 1, "total": 114688, "free": 114688 - 8192 - used, "files": list})
	case r.Method == http.MethodGet && r.URL.Path == "/api/file":
		if d, ok := f.files[name]; ok {
			w.Write(d)
		} else {
			http.NotFound(w, r)
		}
	case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/api/file/"):
		f.files[strings.TrimPrefix(r.URL.Path, "/api/file/")], _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodPost && r.URL.Path == "/api/file/delete":
		r.ParseForm()
		delete(f.files, r.Form.Get("name"))
		w.WriteHeader(http.StatusNoContent)
	default:
		http.NotFound(w, r)
	}
}

func TestFlashDrive(t *testing.T) {
	fake := &memFlash{files: map[string][]byte{"README.TXT": []byte("hello\n"), "JATEK.CAS": bytes.Repeat([]byte{1}, 3000)}}
	srv := httptest.NewServer(fake)
	defer srv.Close()

	tt := &tuiTest{t: t, out: os.Getenv("PCNET_TEST_OUT")}
	if tt.out == "" {
		tt.out = t.TempDir()
	}
	pcdir := t.TempDir()
	prog := bytes.Repeat([]byte{0x11, 0, 7}, 400)
	os.WriteFile(filepath.Join(pcdir, "SAJAT.CAS"), prog, 0o644)

	tt.screen = tcell.NewSimulationScreen("UTF-8")
	ready := make(chan struct{})
	testHook = func(a *app) { tt.a = a; close(ready) }
	defer func() { testHook = nil }()
	done := make(chan error, 1)
	go func() {
		// A 6464-es port helyén semmi nem figyel: a PCnet TVC "nem fut".
		done <- Run(Options{Host: "127.0.0.1:1", HTTP: strings.TrimPrefix(srv.URL, "http://"), StartDir: pcdir,
			Screen: tt.screen, Wait: 300 * time.Millisecond})
	}()
	<-ready
	time.Sleep(200 * time.Millisecond)
	tt.screen.SetSize(80, 24)
	tt.a.tv.QueueUpdateDraw(func() {})

	// "Nem sikerült kapcsolódni": a harmadik gomb a TVCnet flash.
	tt.waitFor("TVCnet flash")
	tt.dump("flash_nincs_pcnet")
	tt.key(tcell.KeyRight)
	tt.key(tcell.KeyRight)
	tt.key(tcell.KeyEnter)
	tt.waitFor("JATEK.CAS")
	tt.waitFor("szabad:")
	tt.dump("flash_lista")

	// Feltöltés a PC panelről (F5), a fájl byte-ra pontosan a flash-re kerül.
	tt.gotoRow(tt.a.pc, "SAJAT.CAS")
	tt.key(tcell.KeyF5)
	tt.waitFor("Másolás a TVCnet flash-re")
	tt.key(tcell.KeyEnter)
	tt.waitFor("Másolás: 1 elem kész")
	tt.dump("flash_feltoltes")
	if !bytes.Equal(fake.get("SAJAT.CAS"), prog) {
		t.Errorf("SAJAT.CAS: %d byte a flash-en", len(fake.get("SAJAT.CAS")))
	}

	// Törlés a flash-ről (F8).
	tt.key(tcell.KeyTab)
	tt.gotoRow(tt.a.tvc, "README.TXT")
	tt.key(tcell.KeyF8)
	tt.waitFor("Törlöm a TVCnet flash-ről")
	tt.key(tcell.KeyEnter)
	tt.waitFor("Törlés: 1 elem kész")
	if fake.get("README.TXT") != nil {
		t.Error("a README.TXT a törlés után is megvan")
	}

	// A meghajtóválasztó (d).
	tt.typeText("d")
	tt.waitFor("Jobb panel: meghajtó")
	tt.dump("flash_meghajto")
	tt.key(tcell.KeyEscape)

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
