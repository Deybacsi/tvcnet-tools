// SPDX-License-Identifier: GPL-3.0-or-later

package tui

// A panelek műveletei: másolás és áthelyezés a másik panelre (F5, F6),
// átnevezés (Shift+F6), új könyvtár (F7), törlés (F8).

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/Deybacsi/tvcnet-tools/pcnet/pc/internal/names"
	"github.com/Deybacsi/tvcnet-tools/pcnet/pc/internal/xfer"
)

// upload egy feltöltendő elem: a PC-s útvonal és a név a kártyán.
type upload struct {
	local  string
	pcName string
	name   string
	isDir  bool
}

// verb a művelet neve az ablakokban.
func verb(move bool) string {
	if move {
		return "Áthelyezés"
	}
	return "Másolás"
}

// listNames legfeljebb max nevet sorol fel, a többit "..."-tal jelzi.
func listNames(items []item, max int) string {
	var b strings.Builder
	for i, it := range items {
		if i == max {
			fmt.Fprintf(&b, "\n... és még %d", len(items)-max)
			break
		}
		b.WriteString("\n" + it.name)
		if it.isDir {
			b.WriteString("/")
		}
	}
	return b.String()
}

// copyMove: a kijelölt elemek a másik panelre (F5: másolás, F6: áthelyezés).
// A PC és a TVC között ez feltöltés vagy letöltés; áthelyezésnél a forrás
// csak sikeres átvitel (egyező CRC) után törlődik.
func (a *app) copyMove(p *panel, move bool) {
	items := a.selection(p)
	if len(items) == 0 || !a.connected() {
		return
	}
	if p.remote {
		a.download(items, move)
	} else {
		a.upload(items, move)
	}
}

func (a *app) download(items []item, move bool) {
	srcDir, dstDir := a.tvc.dir, a.pc.dir
	text := fmt.Sprintf("%s a PC-re (%s):%s", verb(move), dstDir, listNames(items, 8))
	a.choose(text, []string{verb(move), "Mégse"}, func(i int) {
		if i != 0 {
			return
		}
		a.runOp(verb(move), len(items), func(s *xfer.Session) error {
			for _, it := range items {
				src, local := xfer.Join(srcDir, it.name), filepath.Join(dstDir, it.name)
				skipped := s.Skipped
				var err error
				if it.isDir {
					err = s.GetTree(src, local)
				} else {
					err = s.GetFile(src, local)
				}
				if errors.Is(err, xfer.ErrSkipped) {
					continue
				}
				if err != nil {
					return err
				}
				if move && s.Skipped == skipped {
					if it.isDir {
						err = s.RemoveTree(src)
					} else {
						err = s.Delete(src)
					}
					if err != nil {
						return err
					}
				}
			}
			return nil
		})
	})
}

func (a *app) upload(items []item, move bool) {
	srcDir, dstDir := a.pc.dir, a.tvc.dir
	// A kártya foglalt nevei a TVC panelből, a névjavaslathoz.
	taken := xfer.Taken{}
	for _, it := range a.tvc.items {
		taken[it.name] = true
	}
	var jobs []upload
	var changed []int
	for _, it := range items {
		u := upload{local: filepath.Join(srcDir, it.name), pcName: it.name, isDir: it.isDir}
		u.name = xfer.SuggestName(it.name, it.isDir, taken)
		if u.name != names.Upper(it.name) {
			changed = append(changed, len(jobs))
		}
		jobs = append(jobs, u)
	}

	start := func() {
		a.runOp(verb(move), len(jobs), func(s *xfer.Session) error {
			for _, j := range jobs {
				target := xfer.Join(dstDir, j.name)
				skipped := s.Skipped
				var err error
				if j.isDir {
					err = s.PutInto(j.local, target)
				} else {
					err = s.PutFile(j.local, target)
				}
				if errors.Is(err, xfer.ErrSkipped) {
					continue
				}
				if err != nil {
					return err
				}
				if move && s.Skipped == skipped {
					if err := os.RemoveAll(j.local); err != nil {
						return err
					}
				}
			}
			return nil
		})
	}

	target := "a TVC-re"
	if a.drive == driveFlash {
		target = "a TVCnet flash-re"
	}
	title := fmt.Sprintf("%s %s (%s)", verb(move), target, dstDir)
	switch {
	case len(changed) == 0:
		a.choose(title+":"+listNames(items, 8), []string{verb(move), "Mégse"}, func(i int) {
			if i == 0 {
				start()
			}
		})
	case len(changed) > 8:
		// Sok átírandó névnél nem fér ki egy űrlap: csak megmutatjuk a javaslatokat.
		var b strings.Builder
		for k, i := range changed {
			if k == 8 {
				fmt.Fprintf(&b, "\n... és még %d", len(changed)-8)
				break
			}
			fmt.Fprintf(&b, "\n%s -> %s", jobs[i].pcName, jobs[i].name)
		}
		a.choose(title+"\nA kártya 8.3-as neveket ismer, ezek a nevek változnak:"+b.String(),
			[]string{verb(move), "Mégse"}, func(i int) {
				if i == 0 {
					start()
				}
			})
	default:
		// Űrlap: minden megváltozott név átírható.
		form := tview.NewForm()
		for _, i := range changed {
			label := jobs[i].pcName
			if len([]rune(label)) > 28 {
				label = string([]rune(label)[:27]) + "…"
			}
			form.AddInputField(tview.Escape(label)+" ->", jobs[i].name, 14, nil, nil)
		}
		form.AddButton(verb(move), func() {
			for k, i := range changed {
				v := names.Upper(strings.TrimSpace(form.GetFormItem(k).(*tview.InputField).GetText()))
				if err := names.CheckComponent(v, !jobs[i].isDir); err != nil {
					a.message("Hibás név: %v", err)
					return
				}
				jobs[i].name = v
			}
			a.closeDialog()
			start()
		})
		form.AddButton("Mégse", a.closeDialog)
		form.SetCancelFunc(a.closeDialog)
		form.SetBorder(true).SetTitle(" " + title + ": a kártya 8.3-as neveket ismer ")
		dialogBox(form.Box)
		for k := 0; k < form.GetFormItemCount(); k++ {
			if f, ok := form.GetFormItem(k).(*tview.InputField); ok {
				f.SetBackgroundColor(colDialog) // a mező utáni rész is szürke legyen
			}
		}
		form.SetLabelColor(colDialogFg).SetFieldBackgroundColor(colBar).SetFieldTextColor(colDialogFg).
			SetButtonStyle(tcell.StyleDefault.Background(colDialogFg).Foreground(colDialog)).
			SetButtonActivatedStyle(tcell.StyleDefault.Background(colBar).Foreground(colDialogFg))
		a.dialog(form, 72, 2*len(changed)+5)
	}
}

// rename: a kurzor alatti elem átnevezése helyben (a kártyán áthelyezés is
// lehet, ha az új név egy útvonal).
func (a *app) rename(p *panel) {
	r, _ := p.table.GetSelection()
	if r < 0 || r >= len(p.items) || p.items[r].name == ".." {
		return
	}
	it := p.items[r]
	a.input("Új név: "+it.name, it.name, func(newName string) {
		if !p.remote {
			if err := os.Rename(filepath.Join(p.dir, it.name), filepath.Join(p.dir, newName)); err != nil {
				a.message("Hiba: %v", err)
			}
			a.loadPC(newName)
			return
		}
		src := xfer.Join(p.dir, it.name)
		dst := xfer.Clean(p.dir + "/" + newName)
		if strings.HasPrefix(newName, "/") {
			dst = xfer.Clean(newName)
		}
		if err := names.CheckPath(dst, !it.isDir); err != nil {
			a.message("Hibás név: %v", err)
			return
		}
		a.runOp("Átnevezés", 1, func(s *xfer.Session) error {
			if it.isDir {
				return s.MoveTree(src, dst)
			}
			return s.MoveFile(src, dst)
		})
	})
}

// mkdir: új könyvtár az aktív panelben.
func (a *app) mkdir(p *panel) {
	a.input("Új könyvtár", "", func(name string) {
		if !p.remote {
			if err := os.Mkdir(filepath.Join(p.dir, name), 0o755); err != nil {
				a.message("Hiba: %v", err)
			}
			a.loadPC(name)
			return
		}
		dst := xfer.Clean(p.dir + "/" + name)
		if err := names.CheckPath(dst, false); err != nil {
			a.message("Hibás név: %v", err)
			return
		}
		a.runOp("Új könyvtár", 1, func(s *xfer.Session) error {
			return s.Mkdir(dst, false)
		})
	})
}

// remove: a kijelölt elemek törlése megerősítés után (a könyvtár a tartalmával).
func (a *app) remove(p *panel) {
	items := a.selection(p)
	if len(items) == 0 {
		return
	}
	where := "a PC-ről"
	if p.remote {
		where = "a TVC kártyájáról"
		if a.drive == driveFlash {
			where = "a TVCnet flash-ről"
		}
	}
	text := fmt.Sprintf("Törlöm %s (a könyvtárat a tartalmával)?%s", where, listNames(items, 8))
	a.choose(text, []string{"Törlés", "Mégse"}, func(i int) {
		if i != 0 {
			return
		}
		if !p.remote {
			for _, it := range items {
				if err := os.RemoveAll(filepath.Join(p.dir, it.name)); err != nil {
					a.message("Hiba: %v", err)
					break
				}
			}
			a.loadPC("")
			return
		}
		dir := p.dir
		a.runOp("Törlés", len(items), func(s *xfer.Session) error {
			for _, it := range items {
				var err error
				if it.isDir {
					err = s.RemoveTree(xfer.Join(dir, it.name))
				} else {
					err = s.Delete(xfer.Join(dir, it.name))
				}
				if err != nil {
					return err
				}
			}
			return nil
		})
	})
}
