// SPDX-License-Identifier: GPL-3.0-or-later

// Package tui a PCnet terminálos felülete: két panel, bal oldalon a PC egy
// mappája, jobb oldalon a TVC NanoSD kártyája, a Norton Commander mintájára.
//
// A felület a tview könyvtárra épül (github.com/rivo/tview). A tview a
// képernyőt egy goroutine-ban, eseményekből rajzolja: a billentyűkre a
// SetInputCapture és a SetSelectedFunc visszahívásai felelnek. A hálózati
// műveletek lassúak (egy fájl másodpercekig tart), ezért külön goroutine-ban
// futnak (work); a képernyőt onnan csak a QueueUpdateDraw-val szabad
// módosítani, ami a tview saját goroutine-jában futtatja a függvényt.
//
// Egyszerre egy hálózati művelet fut (a protokollban is egy kérés lehet
// úton); amíg fut, a folyamatjelző ablak látszik, és csak az ESC számít.
package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/Deybacsi/tvcnet-tools/pcnet/pc/internal/discover"
	"github.com/Deybacsi/tvcnet-tools/pcnet/pc/internal/flash"
	"github.com/Deybacsi/tvcnet-tools/pcnet/pc/internal/proto"
	"github.com/Deybacsi/tvcnet-tools/pcnet/pc/internal/xfer"
)

// Options a TUI beállításai.
type Options struct {
	Host     string        // kézi cím (gép:port); üres: keresés a hálózaton
	StartDir string        // a PC panel kezdő mappája; üres: az aktuális mappa
	Screen   tcell.Screen  // nil: a valódi terminál (a teszt szimulált képernyőt ad)
	Wait     time.Duration // a kapcsolódás újrapróbálásának ideje (alapból 15 s)
	// A TVCnet weboldala (gép vagy gép:port) a flash-hez; üres: a PCnet címének gépe, a 80-as port
	HTTP string
}

// A jobb panel meghajtói
const (
	driveTVC   = iota // a TVC kártyája a PCnet TVC-n keresztül
	driveFlash        // a TVCnet saját flash-e a weboldal API-ján
)

// Az oldalak (tview.Pages) nevei. A "main" a két panel, a többi ablak fölötte.
const (
	pageMain     = "main"
	pageProgress = "progress"
	pageAsk      = "ask"
	pageDialog   = "dialog"
)

// app a felület állapota.
type app struct {
	opts   Options
	tv     *tview.Application
	pages  *tview.Pages
	header *tview.TextView
	status *tview.TextView
	pc     *panel
	tvc    *panel
	active *panel

	addr  string        // a kapcsolat címe
	conn  *proto.Conn   // a PCnet TVC kapcsolat; nil, ha nincs
	sess  *xfer.Session // a PCnet TVC munkamenete; nil, ha nincs kapcsolat
	flash *xfer.Session // a TVCnet flash munkamenete; nil, amíg nem választották
	fc    *flash.Client
	drive int // a jobb panel meghajtója: driveTVC vagy driveFlash

	busy     atomic.Bool // fut-e egy hálózati művelet
	cancel   atomic.Bool // ESC-et ütöttek a művelet alatt
	progress *tview.TextView
	started  time.Time // az aktuális fájl átvitelének kezdete (a sebességhez)
}

// testHook: a teszt itt kapja meg a felület állapotát (a sorok kereséséhez).
var testHook func(*app)

// Run elindítja a felületet, és a kilépésig fut.
func Run(opts Options) error {
	if opts.Wait == 0 {
		opts.Wait = 15 * time.Second
	}
	applyTheme()
	a := &app{opts: opts, tv: tview.NewApplication()}
	if opts.Screen != nil {
		a.tv.SetScreen(opts.Screen)
	}
	a.build()
	if testHook != nil {
		testHook(a)
	}
	start := opts.StartDir
	if start == "" {
		start, _ = os.Getwd()
	}
	if abs, err := filepath.Abs(start); err == nil {
		start = abs
	}
	a.pc.dir = start
	a.loadPC("")
	a.tvc.render("")
	a.setHeader()
	// A kapcsolódás a felület indulása után kezdődik, hogy a folyamatjelző látszódjon.
	go a.tv.QueueUpdateDraw(a.connect)
	err := a.tv.Run()
	if a.sess != nil {
		a.sess.C.Bye()
		a.sess.C.Close()
	}
	return err
}

// cur a jobb panel meghajtójának munkamenete (nil: nincs kapcsolat).
func (a *app) cur() *xfer.Session {
	if a.drive == driveFlash {
		return a.flash
	}
	return a.sess
}

// flashHost a TVCnet weboldalának címe; üres, ha még nem ismert.
func (a *app) flashHost() string {
	if a.opts.HTTP != "" {
		return a.opts.HTTP
	}
	if a.addr != "" {
		return flash.HostOf(a.addr)
	}
	return ""
}

// useTVC: a jobb panel a TVC egy meghajtója (az Info.Drives indexe; -1: a
// kiválasztott marad).
func (a *app) useTVC(idx int) {
	a.drive = driveTVC
	a.tvc.label = "TVC"
	if a.sess == nil {
		a.setHeader()
		a.tvc.setItems(nil, "/", "")
		a.message("Nincs kapcsolat a PCnet TVC-vel.")
		return
	}
	if idx < 0 || idx == a.conn.Drive {
		a.tvc.label = a.driveLabel()
		a.setHeader()
		a.loadTVC(a.sess.Cwd(), "")
		return
	}
	s := a.sess
	var entries []proto.Entry
	a.work("Meghajtó", func() error {
		if err := a.conn.SelectDrive(idx); err != nil {
			return err
		}
		if err := s.Resync(); err != nil {
			return err
		}
		var err error
		entries, err = s.ListDir(s.Cwd())
		return err
	}, func(err error) error {
		a.tvc.label = a.driveLabel()
		a.setHeader()
		if proto.IsStatus(err, proto.NoSD) {
			a.tvc.setItems(nil, "/", "")
			a.message("%v", err)
			return nil
		}
		if err == nil {
			a.tvc.setItems(entries, s.Cwd(), "")
		}
		return err
	})
}

// driveLabel a jobb panel felirata a TVC kiválasztott meghajtójához.
func (a *app) driveLabel() string {
	if a.conn != nil {
		if d := a.conn.Current(); d != nil {
			return d.Name
		}
	}
	return "TVC"
}

// useFlash: a jobb panel a TVCnet flash-e.
func (a *app) useFlash() {
	host := a.flashHost()
	if host == "" {
		a.message("A TVCnet címe még nem ismert.")
		return
	}
	if a.flash == nil {
		a.fc = flash.New(host)
		s, _ := xfer.New(a.fc) // a flash Pwd-je nem ad hibát
		s.Progress = a.onProgress
		s.Ask = a.onAsk
		s.Canceled = a.cancel.Load
		s.Notice = func(msg string) { a.tv.QueueUpdateDraw(func() { a.message("%s", msg) }) }
		a.flash = s
	}
	a.drive = driveFlash
	a.tvc.label = "Flash"
	a.loadTVC("/", "")
}

// chooseDrive a jobb panel meghajtójának kiválasztása (F9 vagy d).
func (a *app) chooseDrive() {
	list := tview.NewList()
	current := 0
	if a.conn == nil {
		list.AddItem("TVC", "nincs kapcsolat a PCnet TVC-vel", '1', func() {
			a.closeDialog()
			a.useTVC(-1)
		})
	} else {
		if len(a.conn.Info.Drives) == 0 {
			list.AddItem("TVC", "a TVC-ben nincs tároló (NanoSD, TVC256k++)", '1', func() {
				a.closeDialog()
				a.useTVC(-1)
			})
		}
		for i, d := range a.conn.Info.Drives {
			about := d.About
			if d.Flags&proto.DriveReady == 0 {
				about += ", üres"
			}
			if d.Flags&proto.DriveWritable == 0 {
				about += ", csak olvasható"
			}
			idx := i
			list.AddItem("TVC: "+d.Name, about, rune('1'+i), func() {
				a.closeDialog()
				a.useTVC(idx)
			})
			if a.drive == driveTVC && i == a.conn.Drive {
				current = i
			}
		}
	}
	list.AddItem("TVCnet flash", "a TVCnet saját tárolója (a weboldalán át, a TVC nélkül is)", 'f', func() {
		a.closeDialog()
		a.useFlash()
	})
	list.SetBorder(true).SetTitle(" Jobb panel: meghajtó ")
	dialogList(list)
	if a.drive == driveFlash {
		current = list.GetItemCount() - 1
	}
	list.SetCurrentItem(current)
	list.SetDoneFunc(a.closeDialog)
	a.dialog(list, 66, 2*list.GetItemCount()+2)
}

// build összerakja a képernyőt: fejléc, a két panel, állapotsor, billentyűk.
func (a *app) build() {
	// Fejléc: fekete a ciánon, mint az MC menüsora.
	a.header = tview.NewTextView().SetDynamicColors(true)
	a.header.SetBackgroundColor(colBar)
	a.header.SetTextColor(tcell.ColorBlack)
	a.status = tview.NewTextView().SetDynamicColors(true)
	a.status.SetTextColor(colDir)
	// Csak az F billentyűk, sorrendben; a többi (Tab, Enter, Insert, a betűs
	// párok, Shift+F6: átnevezés) a README-ben van leírva.
	keys := tview.NewTextView().SetDynamicColors(true).SetText(keyBar(
		"F2", "Frissít", "F5", "Másol", "F6", "Áthelyez", "F7", "Új könyvtár", "F8", "Töröl", "F9", "Meghajtó",
		"F10", "Kilép"))
	keys.SetBackgroundColor(tcell.ColorBlack)

	a.pc = newPanel(false)
	a.tvc = newPanel(true)
	a.pc.table.SetSelectedFunc(func(row, _ int) { a.enter(a.pc, row) })
	a.tvc.table.SetSelectedFunc(func(row, _ int) { a.enter(a.tvc, row) })

	panels := tview.NewFlex().
		AddItem(a.pc.table, 0, 1, true).
		AddItem(a.tvc.table, 0, 1, false)
	main := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(a.header, 1, 0, false).
		AddItem(panels, 0, 1, true).
		AddItem(a.status, 1, 0, false).
		AddItem(keys, 1, 0, false)

	a.pages = tview.NewPages().AddPage(pageMain, main, true, true)
	a.tv.SetRoot(a.pages, true)
	a.tv.SetInputCapture(a.onKey)
	a.focus(a.pc)
}

// focus az aktív panelt állítja (a keretének színe jelzi).
func (a *app) focus(p *panel) {
	a.active = p
	for _, q := range []*panel{a.pc, a.tvc} {
		// A kijelölő sáv csak az aktív panelen látszik, mint az MC-ben.
		if q == p {
			q.table.SetBorderColor(colActive)
			q.table.SetTitleColor(colMarked)
			q.table.SetSelectedStyle(tcell.StyleDefault.Background(colBar).Foreground(tcell.ColorBlack))
		} else {
			q.table.SetBorderColor(colBorder)
			q.table.SetTitleColor(colBorder)
			q.table.SetSelectedStyle(tcell.StyleDefault.Background(colPanel).Foreground(colFile))
		}
	}
	a.tv.SetFocus(p.table)
}

func (a *app) other(p *panel) *panel {
	if p == a.pc {
		return a.tvc
	}
	return a.pc
}

// setHeader a fejléc: a kapcsolat adatai.
func (a *app) setHeader() {
	if a.drive == driveFlash && a.fc != nil {
		a.header.SetText(fmt.Sprintf(" TVCnet flash %s | szabad: %s / %s", tview.Escape(a.flashHost()),
			formatSize(int64(a.fc.Free)), formatSize(int64(a.fc.Total))))
		return
	}
	if a.conn == nil {
		a.header.SetText(" PCnet  [maroon]nincs kapcsolat[-]")
		return
	}
	i := a.conn.Info
	drv := "[maroon]nincs tároló[-]"
	if d := a.conn.Current(); d != nil {
		drv = tview.Escape(d.Name) + " (" + tview.Escape(d.About) + ")"
		if d.Flags&proto.DriveReady == 0 {
			drv += " [maroon]üres[-]"
		}
		if d.Flags&proto.DriveWritable == 0 {
			drv += " csak olvasható"
		}
	}
	a.header.SetText(fmt.Sprintf(" TVCnet %s | PCnet TVC %s | %s",
		tview.Escape(a.addr), tview.Escape(i.Program), drv))
}

// message egy sor az állapotsorban.
func (a *app) message(format string, args ...any) {
	a.status.SetText(" " + tview.Escape(fmt.Sprintf(format, args...)))
}

// ---------------------------------------------------------------------------
// Billentyűk
// ---------------------------------------------------------------------------

// onKey minden billentyűt először ez kap. Ha nil-t ad vissza, a billentyű
// nem jut tovább (a táblázathoz vagy az ablakhoz).
func (a *app) onKey(ev *tcell.EventKey) *tcell.EventKey {
	front, _ := a.pages.GetFrontPage()
	switch front {
	case pageMain:
	case pageProgress:
		// Művelet közben csak az ESC számít: a következő kérés előtt megáll.
		if ev.Key() == tcell.KeyEscape {
			a.cancel.Store(true)
			a.message("Megszakítás...")
		}
		return nil
	default:
		// Egy ablak van elöl (kérdés, név megadása): az kezeli a billentyűket.
		return ev
	}

	p := a.active
	switch ev.Key() {
	case tcell.KeyTab, tcell.KeyBacktab:
		a.focus(a.other(p))
		return nil
	case tcell.KeyF5:
		a.copyMove(p, false)
		return nil
	case tcell.KeyF6:
		if ev.Modifiers()&tcell.ModShift != 0 {
			a.rename(p)
		} else {
			a.copyMove(p, true)
		}
		return nil
	case tcell.KeyF18: // a Shift+F6 sok terminálon F18-ként jön
		a.rename(p)
		return nil
	case tcell.KeyF7:
		a.mkdir(p)
		return nil
	case tcell.KeyF8, tcell.KeyDelete:
		a.remove(p)
		return nil
	case tcell.KeyF2:
		a.refresh()
		return nil
	case tcell.KeyF9:
		a.chooseDrive()
		return nil
	case tcell.KeyF10:
		a.tv.Stop()
		return nil
	case tcell.KeyInsert:
		a.toggleMark(p)
		return nil
	case tcell.KeyBackspace, tcell.KeyBackspace2:
		a.enter(p, 0)
		return nil
	case tcell.KeyRune:
		switch ev.Rune() {
		case 'c':
			a.copyMove(p, false)
		case 'm':
			a.copyMove(p, true)
		case 'r':
			a.rename(p)
		case 'k':
			a.mkdir(p)
		case 'u':
			a.refresh()
		case 'q':
			a.tv.Stop()
		case 'd':
			a.chooseDrive()
		case ' ':
			a.toggleMark(p)
		default:
			return ev
		}
		return nil
	}
	return ev
}

// ---------------------------------------------------------------------------
// Háttérműveletek
// ---------------------------------------------------------------------------

// work egy hálózati (vagy hosszú) műveletet futtat külön goroutine-ban. Közben
// a folyamatjelző ablak látszik. A fn végeztével a done a tview
// goroutine-jában fut, az fn hibájával; amit a done visszaad, azt a
// handleErr írja ki (nil: nincs mit kiírni, pl. mert a done kezelte).
func (a *app) work(title string, fn func() error, done func(error) error) {
	if !a.busy.CompareAndSwap(false, true) {
		return
	}
	a.cancel.Store(false)
	a.progress = tview.NewTextView().SetDynamicColors(true)
	a.progress.SetBorder(true).SetTitle(" " + title + " ")
	dialogBox(a.progress.Box)
	a.progress.SetBackgroundColor(colDialog) // a TextView saját háttere is (nem csak a Box-é)
	a.progress.SetTextColor(colDialogFg)
	a.progress.SetText("\n Várakozás a TVC-re...\n\n [navy]ESC: megszakítás[-]")
	a.pages.AddPage(pageProgress, center(a.progress, 60, 8), true, true)
	go func() {
		err := fn()
		a.tv.QueueUpdateDraw(func() {
			a.pages.RemovePage(pageProgress)
			a.busy.Store(false)
			a.focus(a.active)
			if done != nil {
				err = done(err)
			}
			a.handleErr(err)
		})
	}()
}

// handleErr kiírja a hibát. Ha a kapcsolat szakadt meg, újrakapcsolódást ajánl.
func (a *app) handleErr(err error) {
	var ce *proto.ConnError
	switch {
	case err == nil:
	case errors.As(err, &ce):
		if a.sess != nil {
			a.sess.C.Close()
			a.sess, a.conn = nil, nil
		}
		a.setHeader()
		a.choose("A kapcsolat megszakadt:\n"+err.Error(), []string{"Újrakapcsolódás", "Kilépés"}, func(i int) {
			if i == 0 {
				a.connect()
			} else {
				a.tv.Stop()
			}
		})
	case errors.Is(err, xfer.ErrCanceled):
		a.message("Megszakítva.")
	default:
		a.message("Hiba: %v", err)
		a.choose("Hiba:\n"+err.Error(), []string{"OK"}, nil)
	}
}

// onProgress a xfer visszahívása (a munka goroutine-jából).
func (a *app) onProgress(p xfer.Progress) {
	a.tv.QueueUpdateDraw(func() {
		if a.progress == nil {
			return
		}
		if p.Done == 0 {
			a.started = time.Now()
		}
		const width = 40
		bar, pct := "", ""
		if p.Total > 0 {
			n := int(p.Done * width / p.Total)
			bar = "[navy]" + strings.Repeat("█", n) + "[gray]" + strings.Repeat("░", width-n) + "[-]"
			pct = fmt.Sprintf("%3d%%", p.Done*100/p.Total)
		}
		speed, rest := "", ""
		if el := time.Since(a.started).Seconds(); el > 0.5 && p.Done > 0 {
			bps := float64(p.Done) / el
			speed = fmt.Sprintf("%.1f KB/s", bps/1024)
			if p.Total > p.Done {
				left := time.Duration(float64(p.Total-p.Done)/bps) * time.Second
				rest = "hátra: " + left.Round(time.Second).String()
			}
		}
		a.progress.SetTitle(" " + p.Op + " ")
		a.progress.SetText(fmt.Sprintf("\n %s\n %s %s\n %d / %d byte   %s   %s\n\n [navy]ESC: megszakítás[-]",
			tview.Escape(p.Name), bar, pct, p.Done, p.Total, speed, rest))
	})
}

// onAsk a felülírás kérdése (a munka goroutine-jából): ablakot nyit, és
// megvárja a választ.
func (a *app) onAsk(target string) xfer.Answer {
	answer := make(chan xfer.Answer, 1)
	a.tv.QueueUpdateDraw(func() {
		m := newModal().
			SetText(target + "\nmár létezik. Felülírjam?").
			AddButtons([]string{"Igen", "Nem", "Mindet", "Egyiket sem"}).
			SetDoneFunc(func(i int, _ string) {
				a.pages.RemovePage(pageAsk)
				a.tv.SetFocus(a.progress)
				switch i {
				case 0:
					answer <- xfer.Yes
				case 2:
					answer <- xfer.All
				case 3:
					answer <- xfer.None
				default: // "Nem" vagy ESC
					answer <- xfer.No
				}
			})
		a.pages.AddPage(pageAsk, m, true, true)
		a.tv.SetFocus(m)
	})
	return <-answer
}

// ---------------------------------------------------------------------------
// Kapcsolódás
// ---------------------------------------------------------------------------

// connect: kézi címnél közvetlenül kapcsolódik, különben keres.
func (a *app) connect() {
	if a.opts.Host != "" {
		a.dial(a.opts.Host)
		return
	}
	var devs []discover.Device
	a.work("TVCnet keresése", func() error {
		devs = discover.Find(context.Background(), false, func(step string) {
			a.tv.QueueUpdateDraw(func() {
				a.progress.SetText("\n Keresés: " + tview.Escape(step) + "...\n\n [navy]ESC: megszakítás[-]")
			})
		})
		return nil
	}, func(error) error {
		switch len(devs) {
		case 0:
			a.askAddress("Nem találtam TVCnet-et a hálózaton.")
		case 1:
			a.dial(devs[0].Addr())
		default:
			list := tview.NewList()
			for _, d := range devs {
				addr := d.Addr()
				list.AddItem(addr, "firmware "+d.Firmware+", "+d.Source, 0, func() {
					a.pages.RemovePage(pageDialog)
					a.dial(addr)
				})
			}
			list.SetBorder(true).SetTitle(" Több TVCnet van: melyikhez kapcsolódjak? ")
			dialogList(list)
			a.dialog(list, 60, 2*len(devs)+2)
		}
		return nil
	})
}

// dial kapcsolódik a címhez, és listázza a kártya aktuális könyvtárát.
func (a *app) dial(addr string) {
	a.addr = addr
	var entries []proto.Entry
	a.work("Kapcsolódás: "+addr, func() error {
		c, err := proto.Dial(addr, a.opts.Wait)
		if err != nil {
			return err
		}
		s, err := xfer.New(c)
		if err != nil {
			c.Close()
			return err
		}
		s.Progress = a.onProgress
		s.Ask = a.onAsk
		s.Canceled = a.cancel.Load
		s.Notice = func(msg string) { a.tv.QueueUpdateDraw(func() { a.message("%s", msg) }) }
		a.sess, a.conn = s, c
		if a.drive == driveFlash {
			return nil
		}
		a.tvc.dir = s.Cwd()
		entries, err = s.ListDir(a.tvc.dir)
		return err
	}, func(err error) error {
		a.setHeader()
		if err != nil && a.sess == nil {
			a.askAddress(fmt.Sprintf("Nem sikerült kapcsolódni (%s):\n%v", addr, err))
			return nil
		}
		if a.drive == driveFlash {
			a.message("Kapcsolódva: %s", addr)
			return nil
		}
		a.tvc.label = a.driveLabel()
		if proto.IsStatus(err, proto.NoSD) {
			// Kártya nélkül is kapcsolódva maradunk, csak a TVC panel üres.
			a.tvc.setItems(nil, "/", "")
			a.message("Kapcsolódva: %s (nincs NanoSD vagy SD kártya)", addr)
			return nil
		}
		if err != nil {
			return err
		}
		a.tvc.setItems(entries, a.tvc.dir, "")
		a.message("Kapcsolódva: %s", addr)
		return nil
	})
}

// askAddress egy cím megadását kéri (vagy a kilépést).
func (a *app) askAddress(why string) {
	buttons := []string{"Cím megadása", "Újrapróbálás", "Kilépés"}
	if a.flashHost() != "" {
		// A TVCnet flash-e a PCnet TVC nélkül is elérhető.
		buttons = []string{"Cím megadása", "Újrapróbálás", "TVCnet flash", "Kilépés"}
	}
	a.choose(why, buttons, func(i int) {
		if i >= 0 && buttons[i] == "TVCnet flash" {
			a.useFlash()
			return
		}
		switch i {
		case 0:
			a.input("A TVCnet címe (gép vagy gép:port)", a.opts.Host, func(s string) {
				if !strings.Contains(s, ":") {
					s += fmt.Sprintf(":%d", proto.DefaultPort)
				}
				a.opts.Host = s
				a.dial(s)
			})
		case 1:
			a.connect()
		default:
			a.tv.Stop()
		}
	})
}

// ---------------------------------------------------------------------------
// Ablakok
// ---------------------------------------------------------------------------

// center egy w x h méretű elemet a képernyő közepére tesz.
func center(p tview.Primitive, w, h int) tview.Primitive {
	return tview.NewFlex().
		AddItem(nil, 0, 1, false).
		AddItem(tview.NewFlex().SetDirection(tview.FlexRow).
			AddItem(nil, 0, 1, false).
			AddItem(p, h, 0, true).
			AddItem(nil, 0, 1, false), w, 0, true).
		AddItem(nil, 0, 1, false)
}

func (a *app) dialog(p tview.Primitive, w, h int) {
	a.pages.AddPage(pageDialog, center(p, w, h), true, true)
	a.tv.SetFocus(p)
}

func (a *app) closeDialog() {
	a.pages.RemovePage(pageDialog)
	a.focus(a.active)
}

// choose egy kérdés gombokkal; a done a gomb sorszámát kapja (ESC: -1).
func (a *app) choose(text string, buttons []string, done func(int)) {
	m := newModal().SetText(text).AddButtons(buttons).SetDoneFunc(func(i int, _ string) {
		a.closeDialog()
		if done != nil {
			done(i)
		}
	})
	a.pages.AddPage(pageDialog, m, true, true)
	a.tv.SetFocus(m)
}

// input egy szöveg bekérése; ESC: mégse.
func (a *app) input(title, value string, done func(string)) {
	f := tview.NewInputField().SetText(value).SetFieldWidth(50)
	f.SetBorder(true).SetTitle(" " + title + " (Enter: rendben, ESC: mégse) ")
	dialogBox(f.Box)
	f.SetLabelColor(colDialogFg).SetFieldBackgroundColor(colBar).SetFieldTextColor(colDialogFg)
	f.SetDoneFunc(func(k tcell.Key) {
		text := strings.TrimSpace(f.GetText())
		a.closeDialog()
		if k == tcell.KeyEnter && text != "" {
			done(text)
		}
	})
	a.dialog(f, 70, 3)
}

// ---------------------------------------------------------------------------
// Panelek
// ---------------------------------------------------------------------------

// item egy sor a panelben. Az első sor a ".." (a szülő), ha nem a gyökérben vagyunk.
type item struct {
	name   string
	isDir  bool
	size   int64
	marked bool
}

type panel struct {
	remote bool   // true: a TVC kártyája (vagy a TVCnet flash-e)
	label  string // a felirat eleje: "PC", "TVC" vagy "Flash"
	table  *tview.Table
	dir    string // PC: abszolút mappa; TVC: abszolút útvonal a kártyán
	items  []item
}

func newPanel(remote bool) *panel {
	p := &panel{remote: remote, label: "PC", table: tview.NewTable().SetSelectable(true, false)}
	if remote {
		p.label = "TVC"
	}
	p.table.SetBorder(true)
	p.table.SetSelectedStyle(tcell.StyleDefault.Background(colBar).Foreground(tcell.ColorBlack))
	return p
}

// title a panel kerete fölötti felirat.
func (p *panel) title() string {
	return " " + p.label + ": " + p.dir + " "
}

// atRoot: a panel a gyökérben van-e (nincs ".." sor).
func (p *panel) atRoot() bool {
	if p.remote {
		return p.dir == "/" || p.dir == ""
	}
	return filepath.Dir(p.dir) == p.dir
}

// render újrarajzolja a táblázatot; a kurzor a keep nevű soron marad.
func (p *panel) render(keep string) {
	p.table.Clear()
	p.table.SetTitle(p.title())
	sel := 0
	for r, it := range p.items {
		name, size := it.name, ""
		color := colFile
		switch {
		case it.name == "..":
			size = "fel"
			color = colDir
		case it.isDir:
			name += "/"
			size = "könyvtár"
			color = colDir
		default:
			size = formatSize(it.size)
		}
		if it.marked {
			name = "*" + name
			color = colMarked
		} else {
			name = " " + name
		}
		p.table.SetCell(r, 0, tview.NewTableCell(tview.Escape(name)).SetTextColor(color).SetExpansion(1))
		p.table.SetCell(r, 1, tview.NewTableCell(size).SetTextColor(color).SetAlign(tview.AlignRight))
		if it.name == keep {
			sel = r
		}
	}
	p.table.Select(sel, 0)
}

// formatSize a fájlméret a panelben: 100 000 byte alatt byte-ban, fölötte
// kb-ban, 1 Mb-tól Mb-ban, 1 Gb-tól Gb-ban (1000-es váltószámmal, egészre
// kerekítve). Az ezreseket szóköz választja el: "12 345 b", "640 kb", "1 Mb".
func formatSize(n int64) string {
	switch {
	case n < 100_000:
		return groupThousands(n) + " b"
	case n < 999_500:
		return groupThousands((n+500)/1000) + " kb"
	case n < 999_500_000:
		return groupThousands((n+500_000)/1_000_000) + " Mb"
	}
	return groupThousands((n+500_000_000)/1_000_000_000) + " Gb"
}

// groupThousands egy szám hármas csoportokban, szóközzel: 12345 -> "12 345".
func groupThousands(n int64) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + " " + s[i:]
	}
	return s
}

// setItems a kártya listája a panelbe.
func (p *panel) setItems(entries []proto.Entry, dir, keep string) {
	p.dir = dir
	xfer.SortEntries(entries)
	p.items = p.items[:0]
	if !p.atRoot() {
		p.items = append(p.items, item{name: "..", isDir: true})
	}
	for _, e := range entries {
		p.items = append(p.items, item{name: e.Name, isDir: e.IsDir, size: int64(e.Size)})
	}
	p.render(keep)
}

// loadPC a PC panel mappájának beolvasása.
func (a *app) loadPC(keep string) {
	p := a.pc
	p.items = p.items[:0]
	if !p.atRoot() {
		p.items = append(p.items, item{name: "..", isDir: true})
	}
	entries, err := os.ReadDir(p.dir)
	if err != nil {
		a.message("Hiba: %v", err)
	}
	var list []item
	for _, e := range entries {
		it := item{name: e.Name(), isDir: e.IsDir()}
		if info, err := e.Info(); err == nil && !e.IsDir() {
			it.size = info.Size()
		}
		list = append(list, it)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].isDir != list[j].isDir {
			return list[i].isDir
		}
		return strings.ToLower(list[i].name) < strings.ToLower(list[j].name)
	})
	p.items = append(p.items, list...)
	p.render(keep)
}

// loadTVC a TVC panel újraolvasása háttérben.
func (a *app) loadTVC(dir, keep string) {
	s := a.cur()
	if s == nil {
		return
	}
	var entries []proto.Entry
	a.work("Lista", func() error {
		var err error
		entries, err = s.ListDir(dir)
		return err
	}, func(err error) error {
		a.setHeader()
		if proto.IsStatus(err, proto.NoSD) {
			a.tvc.setItems(nil, "/", "")
			a.message("%v", err)
			return nil
		}
		if err == nil {
			a.tvc.setItems(entries, xfer.Clean(dir), keep)
		}
		return err
	})
}

func (a *app) refresh() {
	a.loadPC(a.current(a.pc))
	a.loadTVC(a.tvc.dir, a.current(a.tvc))
}

// current a kurzor alatti sor neve.
func (a *app) current(p *panel) string {
	r, _ := p.table.GetSelection()
	if r >= 0 && r < len(p.items) {
		return p.items[r].name
	}
	return ""
}

// enter: belépés a sor könyvtárába (a 0. sor a "..", ha van).
func (a *app) enter(p *panel, row int) {
	if row < 0 || row >= len(p.items) || !p.items[row].isDir {
		return
	}
	name := p.items[row].name
	keep := ""
	if p.remote {
		dir := xfer.Join(p.dir, name)
		if name == ".." {
			dir = xfer.Clean(p.dir + "/..")
			keep = xfer.BaseName(p.dir)
		}
		a.loadTVC(dir, keep)
		return
	}
	if name == ".." {
		keep = filepath.Base(p.dir)
		p.dir = filepath.Dir(p.dir)
	} else {
		p.dir = filepath.Join(p.dir, name)
	}
	a.loadPC(keep)
}

func (a *app) toggleMark(p *panel) {
	r, _ := p.table.GetSelection()
	if r >= 0 && r < len(p.items) && p.items[r].name != ".." {
		p.items[r].marked = !p.items[r].marked
		p.render(p.items[r].name)
		if r+1 < len(p.items) {
			p.table.Select(r+1, 0)
		}
	}
}

// selection a jelölt sorok, vagy ha nincs jelölt, a kurzor alatti (a ".." soha).
func (a *app) selection(p *panel) []item {
	var out []item
	for _, it := range p.items {
		if it.marked {
			out = append(out, it)
		}
	}
	if len(out) == 0 {
		r, _ := p.table.GetSelection()
		if r >= 0 && r < len(p.items) && p.items[r].name != ".." {
			out = append(out, p.items[r])
		}
	}
	return out
}

func (a *app) connected() bool {
	if a.cur() == nil {
		a.message("Nincs kapcsolat a TVC-vel.")
		return false
	}
	return true
}

// runOp egy kártyát is érintő műveletet futtat a háttérben; a végén (hiba
// esetén is) újraolvassa a két panelt, a TVC-t még ugyanabban a goroutine-ban.
func (a *app) runOp(title string, count int, op func(s *xfer.Session) error) {
	if !a.connected() {
		return
	}
	s := a.cur()
	var entries []proto.Entry
	var listErr error
	listed := false
	keepPC, keepTVC := a.current(a.pc), a.current(a.tvc)
	a.work(title, func() error {
		s.ResetAnswers()
		err := op(s)
		var ce *proto.ConnError
		if !errors.As(err, &ce) {
			entries, listErr = s.ListDir(a.tvc.dir)
			listed = listErr == nil
		}
		return err
	}, func(err error) error {
		a.loadPC(keepPC)
		a.setHeader() // a flash szabad helye változhatott
		if listed {
			a.tvc.setItems(entries, a.tvc.dir, keepTVC)
		}
		if err == nil {
			msg := fmt.Sprintf("%s: %d elem kész.", title, count)
			if s.Skipped > 0 {
				msg += fmt.Sprintf(" Kihagyva (már létezett): %d.", s.Skipped)
			}
			a.message("%s", msg)
			return listErr
		}
		return err
	})
}
