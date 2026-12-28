// SPDX-License-Identifier: GPL-3.0-or-later

package tui

// A felület színei a Midnight Commander mintájára: sötétkék panelek,
// cián kijelölő sáv, szürke párbeszédablakok, alul a billentyűk sora
// (szám fehéren a feketén, a felirat feketén a ciánon).
//
// A színek a 16 alapszín közül valók (tcell.ColorNavy = a terminál "kék"
// színe, ColorTeal = "cián", ColorSilver = "világosszürke"), így minden
// terminálon ugyanúgy néznek ki, a 16 színű konzolon is.

import (
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

const (
	colPanel    = tcell.ColorNavy   // a panelek és az állapotsor háttere
	colFile     = tcell.ColorSilver // fájlnév
	colDir      = tcell.ColorWhite  // könyvtár
	colMarked   = tcell.ColorYellow // megjelölt elem
	colBar      = tcell.ColorTeal   // kijelölő sáv, fejléc, billentyű feliratok
	colDialog   = tcell.ColorSilver // párbeszédablakok háttere
	colDialogFg = tcell.ColorBlack
	colBorder   = tcell.ColorSilver // a nem aktív panel kerete
	colActive   = tcell.ColorWhite  // az aktív panel kerete
)

// applyTheme a tview alapszíneit állítja; a tview elemei létrehozáskor ezeket veszik át.
func applyTheme() {
	tview.Styles = tview.Theme{
		PrimitiveBackgroundColor:    colPanel,
		ContrastBackgroundColor:     colBar,
		MoreContrastBackgroundColor: colBar,
		BorderColor:                 colBorder,
		TitleColor:                  colActive,
		GraphicsColor:               colBorder,
		PrimaryTextColor:            colFile,
		SecondaryTextColor:          colMarked,
		TertiaryTextColor:           colBar,
		InverseTextColor:            colDialogFg,
		ContrastSecondaryTextColor:  colDialogFg,
	}
	// A paneleknek dupla vonalas keretük van, mint az MC-ben; a fókuszban lévőé is.
	b := &tview.Borders
	b.Horizontal, b.Vertical = tview.BoxDrawingsDoubleHorizontal, tview.BoxDrawingsDoubleVertical
	b.TopLeft, b.TopRight = tview.BoxDrawingsDoubleDownAndRight, tview.BoxDrawingsDoubleDownAndLeft
	b.BottomLeft, b.BottomRight = tview.BoxDrawingsDoubleUpAndRight, tview.BoxDrawingsDoubleUpAndLeft
	b.HorizontalFocus, b.VerticalFocus = b.Horizontal, b.Vertical
	b.TopLeftFocus, b.TopRightFocus = b.TopLeft, b.TopRight
	b.BottomLeftFocus, b.BottomRightFocus = b.BottomLeft, b.BottomRight
}

// dialogBox egy keretes ablak a szürke háttérrel és fekete betűkkel.
func dialogBox(b *tview.Box) {
	b.SetBackgroundColor(colDialog)
	b.SetBorderColor(colDialogFg)
	b.SetTitleColor(colDialogFg)
}

// newModal egy kérdés gombokkal, szürke ablakban; a kijelölt gomb fekete a ciánon.
func newModal() *tview.Modal {
	// A Modal belső keretét nem lehet utólag színezni: létrehozáskor a
	// Styles.BorderColor-t veszi át, ezért arra az időre feketére állítjuk.
	saved := tview.Styles.BorderColor
	tview.Styles.BorderColor = colDialogFg
	m := tview.NewModal()
	tview.Styles.BorderColor = saved
	m.Box.SetBackgroundColor(colDialog)
	m.SetBackgroundColor(colDialog)
	m.SetTextColor(colDialogFg)
	m.SetButtonStyle(tcell.StyleDefault.Background(colDialogFg).Foreground(colDialog))
	m.SetButtonActivatedStyle(tcell.StyleDefault.Background(colBar).Foreground(colDialogFg))
	return m
}

// dialogList egy választólista a szürke ablakban: a sorok háttere is szürke
// (a tview alapból a panel kékjét adná nekik), a kijelölt sor fekete a ciánon.
func dialogList(l *tview.List) {
	dialogBox(l.Box)
	bg := tcell.StyleDefault.Background(colDialog)
	l.SetMainTextStyle(bg.Foreground(colDialogFg)).
		SetSecondaryTextStyle(bg.Foreground(tcell.ColorNavy)).
		SetShortcutStyle(bg.Foreground(tcell.ColorMaroon)).
		SetSelectedStyle(tcell.StyleDefault.Background(colBar).Foreground(colDialogFg))
}

// keyBar a billentyűk sora: "[szám][felirat]" párok, mint az MC alsó sora.
func keyBar(keys ...string) string {
	var s string
	for i := 0; i+1 < len(keys); i += 2 {
		s += "[white:black]" + keys[i] + "[black:teal]" + keys[i+1] + "[-:black] "
	}
	return s
}
