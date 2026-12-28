// SPDX-License-Identifier: GPL-3.0-or-later

package tui

// A meghajtóváltó egy futó PCnet TVC ellen, amelynél NanoSD és TVC256k++ is
// van (freeTVC: --nanosd 0 --card256 3 --card256-usb DIR). Környezeti változók
// (a PCNET_TEST_DRIVES_ADDR nélkül a teszt kimarad):
//
//	PCNET_TEST_DRIVES_ADDR  a PCnet címe, pl. 127.0.0.1:6464
//	PCNET_TEST_USB          a pendrive mappája (benne egy PEN.TXT)
//	PCNET_TEST_OUT          ide kerülnek a képernyők (pcnet_tui_drives_*.txt, .html)

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
)

func TestFreeTVCDrives(t *testing.T) {
	addr := os.Getenv("PCNET_TEST_DRIVES_ADDR")
	if addr == "" {
		t.Skip("nincs PCNET_TEST_DRIVES_ADDR")
	}
	tt := &tuiTest{t: t, out: os.Getenv("PCNET_TEST_OUT")}
	if tt.out == "" {
		tt.out = t.TempDir()
	}
	usb := os.Getenv("PCNET_TEST_USB")
	pcdir := t.TempDir()
	data := bytes.Repeat([]byte("USB teszt "), 300)
	os.WriteFile(filepath.Join(pcdir, "USBTESZT.BIN"), data, 0o644)

	tt.screen = tcell.NewSimulationScreen("UTF-8")
	ready := make(chan struct{})
	testHook = func(a *app) { tt.a = a; close(ready) }
	defer func() { testHook = nil }()
	done := make(chan error, 1)
	go func() {
		done <- Run(Options{Host: addr, StartDir: pcdir, Screen: tt.screen})
	}()
	<-ready
	time.Sleep(200 * time.Millisecond)
	tt.screen.SetSize(80, 24)
	tt.a.tv.QueueUpdateDraw(func() {})

	tt.waitFor("Kapcsolódva")
	tt.waitFor("NanoSD: / ")
	tt.typeText("d")
	tt.waitFor("Jobb panel: meghajtó")
	tt.waitFor("TVC: USB")
	tt.dump("drives_valaszto")
	tt.typeText("2")
	tt.waitFor("USB: / ")
	tt.waitFor("PEN.TXT")
	tt.dump("drives_usb")

	// Feltöltés a pendrive-ra
	tt.gotoRow(tt.a.pc, "USBTESZT.BIN")
	tt.key(tcell.KeyF5)
	tt.waitFor("Másolás a TVC-re")
	tt.key(tcell.KeyEnter)
	tt.waitFor("Másolás: 1 elem kész")
	tt.wantFile(filepath.Join(usb, "USBTESZT.BIN"), data)
	tt.dump("drives_feltoltes")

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
