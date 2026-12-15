// SPDX-License-Identifier: GPL-3.0-or-later

package names

import "testing"

func TestCheckPath(t *testing.T) {
	// Ugyanazok az esetek, mint a tests/pcnet_client.py BAD_NAME ellenőrzéseiben.
	bad := []string{"TULHOSSZUNEV", "A.BCDE", "A.B.C", "A B", "A*", ".BIN", "/1/2/3/4/5/6/7/8/9", "...", "A."}
	for _, p := range bad {
		if CheckPath(p, false) == nil {
			t.Errorf("CheckPath(%q) jó, pedig hibás", p)
		}
	}
	good := []string{"/", "PCNET", "pcnet/", "../PCNET", "/GAMES/PROG.CAS", "/1/2/3/4/5/6/7/8", ".", ".."}
	for _, p := range good {
		if err := CheckPath(p, false); err != nil {
			t.Errorf("CheckPath(%q): %v", p, err)
		}
	}
	if CheckPath("NOPONT", true) == nil || CheckPath("/GAMES/", true) == nil || CheckPath("..", true) == nil {
		t.Error("needExt: a kiterjesztés nélküli név is jó lett")
	}
	if err := CheckPath("/games/prog.cas", true); err != nil {
		t.Error(err)
	}
	long := "/AAAAAAAA/BBBBBBBB/CCCCCCCC/DDDDDDDD/EEEEEEEE/FFFFFFFF/GGGGGGGG/H"
	if CheckPath(long, false) == nil {
		t.Errorf("a %d karakteres útvonal jó lett", len(long))
	}
}

func TestSuggest(t *testing.T) {
	taken := map[string]bool{"HOSSZUNE.TXT": true, "HOSSZU~1.TXT": true, "PROG.CAS": true}
	isTaken := func(s string) bool { return taken[s] }
	cases := []struct {
		in    string
		isDir bool
		want  string
	}{
		{"prog.cas", false, "PROG.CAS"},           // eleve 8.3: marad, a felülírás kérdése jön
		{"hosszu nev.txt", false, "HOSSZU~2.TXT"}, // foglalt, a ~1 is
		{"Árvíztűrő tükörfúrógép.txt", false, "ARVIZTUR.TXT"},
		{"README", false, "README.BIN"}, // kiterjesztés nélkül
		{"Makefile", true, "MAKEFILE"},  // könyvtárnak nem kell kiterjesztés
		{"archive.tar.gz", false, "ARCHIVET.GZ"},
		{".bashrc", false, "BASHRC.BIN"},
		{"a+b=c.text", false, "A_B_C.TEX"},
		{"Saját könyvtár", true, "SAJATKON"},
	}
	for _, c := range cases {
		if got := Suggest(c.in, c.isDir, isTaken); got != c.want {
			t.Errorf("Suggest(%q) = %q, kell %q", c.in, got, c.want)
		}
		if err := CheckComponent(c.want, !c.isDir); err != nil {
			t.Errorf("a javaslat (%q) nem jó név: %v", c.want, err)
		}
	}
}
