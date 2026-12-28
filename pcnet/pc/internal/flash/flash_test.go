// SPDX-License-Identifier: GPL-3.0-or-later

package flash

// A Client tesztje egy helyi HTTP szerverrel, ami a TVCnet firmware
// web_ui.cpp-jének fájl API-ját utánozza (a valódi TVCnet-tel nincs kipróbálva).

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

	"github.com/Deybacsi/tvcnet-tools/pcnet/pc/internal/proto"
	"github.com/Deybacsi/tvcnet-tools/pcnet/pc/internal/xfer"
)

type fakeTVCnet struct {
	mu    sync.Mutex
	files map[string][]byte
	total int
	busy  bool
	old   bool // v0.4.0-s firmware: nincs PUT
}

func (f *fakeTVCnet) used() int {
	n := 0
	for _, d := range f.files {
		n += len(d)
	}
	return n
}

func (f *fakeTVCnet) ServeHTTP(w http.ResponseWriter, r *http.Request) {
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
		for n, d := range f.files {
			list = append(list, file{n, len(d)})
		}
		sort.Slice(list, func(i, j int) bool { return list[i].N < list[j].N })
		json.NewEncoder(w).Encode(map[string]any{"ok": 1, "total": f.total, "free": f.total - f.used(), "files": list})
	case r.Method == http.MethodGet && r.URL.Path == "/api/file":
		d, ok := f.files[name]
		if !ok {
			http.Error(w, "Nincs ilyen fájl.", http.StatusNotFound)
			return
		}
		w.Write(d)
	case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/api/file/"):
		name = strings.TrimPrefix(r.URL.Path, "/api/file/")
		if f.old {
			http.NotFound(w, r)
			return
		}
		d, _ := io.ReadAll(r.Body)
		switch {
		case f.busy:
			http.Error(w, "busy", http.StatusConflict)
		case f.used()-len(f.files[name])+len(d) > f.total:
			http.Error(w, "full", http.StatusRequestEntityTooLarge)
		default:
			f.files[name] = d
			w.WriteHeader(http.StatusNoContent)
		}
	case r.Method == http.MethodPost && r.URL.Path == "/api/file/delete":
		r.ParseForm()
		if _, ok := f.files[r.Form.Get("name")]; !ok {
			http.Error(w, "nincs", http.StatusNotFound)
			return
		}
		delete(f.files, r.Form.Get("name"))
		w.WriteHeader(http.StatusNoContent)
	default:
		http.NotFound(w, r)
	}
}

func TestClientThroughXfer(t *testing.T) {
	fake := &fakeTVCnet{files: map[string][]byte{"README.TXT": []byte("hello\n")}, total: 100000}
	srv := httptest.NewServer(fake)
	defer srv.Close()
	c := New(strings.TrimPrefix(srv.URL, "http://"))
	s, err := xfer.New(c)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()

	// Feltöltés: egy .CAS byte-ra pontosan (a fejléc a helyén marad), egy nagyobb bináris.
	cas := append(proto.CasHeader(150), bytes.Repeat([]byte{7}, 22)...)
	casPath := filepath.Join(dir, "game.cas")
	os.WriteFile(casPath, cas, 0o644)
	if err := s.PutFile(casPath, "/GAME.CAS"); err != nil {
		t.Fatal(err)
	}
	big := bytes.Repeat([]byte("0123456789"), 1000)
	bigPath := filepath.Join(dir, "big.bin")
	os.WriteFile(bigPath, big, 0o644)
	if err := s.PutFile(bigPath, "/BIG.BIN"); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(fake.files["GAME.CAS"], cas) || !bytes.Equal(fake.files["BIG.BIN"], big) {
		t.Fatal("a feltöltött fájlok nem egyeznek")
	}

	// Lista
	list, err := s.ListDir("/")
	if err != nil || len(list) != 3 || list[1].Name != "GAME.CAS" || list[1].Size != 150 {
		t.Fatalf("lista: %v %v", list, err)
	}
	if c.Total != 100000 || c.Free != uint32(100000-fake.used()) {
		t.Fatalf("hely: %d %d", c.Total, c.Free)
	}

	// Letöltés: a .CAS változatlanul (nem épül elé új fejléc)
	out := filepath.Join(dir, "back.cas")
	if err := s.GetFile("/GAME.CAS", out); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(out); !bytes.Equal(got, cas) {
		t.Fatalf("letöltés: %d byte", len(got))
	}

	// Felülírás kérdés nélkül nem megy: Ask nélkül kimarad
	if err := s.PutFile(casPath, "/GAME.CAS"); err == nil || s.Skipped != 1 {
		t.Fatalf("felülírás: %v, kihagyva %d", err, s.Skipped)
	}

	// Másolás és átnevezés a PC-n keresztül
	if err := s.CopyFile("/BIG.BIN", "/COPY.BIN"); err != nil || !bytes.Equal(fake.files["COPY.BIN"], big) {
		t.Fatalf("másolás: %v", err)
	}
	if err := s.MoveFile("/COPY.BIN", "/MOVED.BIN"); err != nil || fake.files["COPY.BIN"] != nil || fake.files["MOVED.BIN"] == nil {
		t.Fatalf("átnevezés: %v", err)
	}

	// Könyvtár nincs; törlés; hiányzó fájl
	if err := s.Mkdir("/GAMES", false); !proto.IsStatus(err, proto.NotSupported) {
		t.Fatalf("mkdir: %v", err)
	}
	if isDir, _ := s.IsDir("/GAMES"); isDir {
		t.Fatal("IsDir: van könyvtár")
	}
	if err := s.Delete("/MOVED.BIN"); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete("/MOVED.BIN"); !proto.IsStatus(err, proto.NotFound) {
		t.Fatalf("törlés kétszer: %v", err)
	}
	if err := s.GetFile("/NINCS.BIN", filepath.Join(dir, "x")); !proto.IsStatus(err, proto.NotFound) {
		t.Fatalf("hiányzó: %v", err)
	}

	// A TVC éppen beszél, illetve betelt a tároló
	s.Overwrite = true
	fake.busy = true
	if err := s.PutFile(bigPath, "/BIG.BIN"); !proto.IsStatus(err, proto.Busy) {
		t.Fatalf("foglalt: %v", err)
	}
	fake.busy = false

	// Egy név, amit az URL-ben kódolni kell, és egy régi firmware
	if err := s.PutFile(bigPath, "/A#B%C.BIN"); err != nil || !bytes.Equal(fake.files["A#B%C.BIN"], big) {
		t.Fatalf("kódolt név: %v", err)
	}
	fake.old = true
	if err := s.PutFile(bigPath, "/BIG.BIN"); err == nil || !strings.Contains(err.Error(), "v0.4.1") {
		t.Fatalf("régi firmware: %v", err)
	}
	fake.old = false
	fake.total = 20000
	if err := s.PutFile(bigPath, "/BIG2.BIN"); !proto.IsStatus(err, proto.Full) {
		t.Fatalf("betelt: %v", err)
	}
}
