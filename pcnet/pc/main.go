// SPDX-License-Identifier: GPL-3.0-or-later

// A PCnet PC kliense: fájlkezelő a PC és a TVC NanoSD kártyája között, a
// TVCnet-en keresztül. Alparancs nélkül a terminálos felület (TUI) indul,
// alparancsokkal (ls, put, get, ...) szkriptekből is használható.
//
// A protokoll: docs/PCNET_PROTOKOLL.md. A csomagok:
//
//	internal/proto     az üzenetek és egy kapcsolat a PCnet TVC-hez
//	internal/discover  a TVCnet megkeresése a hálózaton
//	internal/names     a 8.3-as nevek ellenőrzése és a névjavaslat
//	internal/xfer      az összetett műveletek (feltöltés, könyvtárak, ...)
//	internal/tui       a terminálos felület
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/Deybacsi/tvcnet-tools/pcnet/pc/internal/discover"
	"github.com/Deybacsi/tvcnet-tools/pcnet/pc/internal/flash"
	"github.com/Deybacsi/tvcnet-tools/pcnet/pc/internal/names"
	"github.com/Deybacsi/tvcnet-tools/pcnet/pc/internal/proto"
	"github.com/Deybacsi/tvcnet-tools/pcnet/pc/internal/tui"
	"github.com/Deybacsi/tvcnet-tools/pcnet/pc/internal/xfer"
)

const usage = `PCnet: fájlkezelő a PC, a TVC NanoSD kártyája és a TVCnet flash-e között.

Használat:
  pcnet [kapcsolók]                       terminálos felület
  pcnet [kapcsolók] <alparancs> [kapcsolók] argumentumok

Alparancsok:
  find                         a TVCnet-ek keresése a hálózaton
  ls [KÖNYVTÁR]                a kártya egy könyvtára
  put [-r] HELYI... [CÉL]      feltöltés a kártyára
  get [-r] TÁVOLI... [HELYI]   letöltés a kártyáról
  rm [-r] TÁVOLI...            fájl törlése (-r: könyvtár a tartalmával)
  mkdir KÖNYVTÁR               könyvtár létrehozása
  rmdir KÖNYVTÁR               üres könyvtár törlése
  cp [-r] FORRÁS CÉL           másolás a kártyán belül
  mv [-r] FORRÁS CÉL           áthelyezés vagy átnevezés a kártyán belül

Kapcsolók (az argumentumok előtt):
  --host CÍM[:PORT]  a TVCnet címe (alapból a PCNET_HOST, vagy keresés);
                     a port alapból 6464
  --drive MEGHAJTÓ   a TVC melyik tárolója: nanosd, usb (TVC256k++
                     pendrive), psram, "256k flash" (ez kettő csak
                     olvasható); alapból az első, amit a TVC talált.
                     --drive flash: a TVCnet saját flash-e (a weboldalán át;
                     a TVC-n nem kell futnia semminek). Egy mappa 8.3-as
                     nevekkel: ls, put, get, rm, cp, mv
  --http CÍM[:PORT]  a TVCnet weboldala a flash-hez (alapból a --host gépe,
                     a 80-as port)
  -f                 a létező célt kérdés nélkül felülírja
  -r                 könyvtár a tartalmával

Két vagy több argumentumnál az utolsó a cél. A cél könyvtár, ha '/'-re
végződik, vagy ha már létező könyvtár. A kártyán a relatív útvonal a TVC
aktuális könyvtárához képest értendő; szkriptben az abszolút útvonal biztosabb.
A kártya csak 8.3-as neveket ismer: a hosszabb PC-s nevekhez a PCnet rövid
nevet javasol (pl. "hosszu nev.txt" -> HOSSZUNE.TXT), és kiírja.

Kilépési kód: 0 rendben, 1 hiba (egy kihagyott fájl is), 2 hibás parancssor.
`

// options a kapcsolók értéke.
type options struct {
	host      string
	http      string
	drive     string
	overwrite bool
	recursive bool
}

func (o *options) register(fs *flag.FlagSet) {
	fs.StringVar(&o.host, "host", o.host, "a TVCnet címe (CÍM[:PORT])")
	fs.StringVar(&o.http, "http", o.http, "a TVCnet weboldala (CÍM[:PORT]) a flash-hez")
	fs.StringVar(&o.drive, "drive", o.drive, "tvc vagy flash")
	fs.BoolVar(&o.overwrite, "f", o.overwrite, "felülírás kérdés nélkül")
	fs.BoolVar(&o.recursive, "r", o.recursive, "könyvtár a tartalmával")
}

// errUsage: hibás parancssor (2-es kilépési kód).
type errUsage struct{ msg string }

func (e errUsage) Error() string { return e.msg }

// errReported: a hibát a parancs már kiírta (több forrásnál fájlonként), a
// végén csak a kilépési kód kell.
type errReported struct{ error }

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	opts := &options{host: os.Getenv("PCNET_HOST")}
	global := flag.NewFlagSet("pcnet", flag.ContinueOnError)
	global.SetOutput(io.Discard)
	opts.register(global)
	if err := global.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Print(usage)
			return 0
		}
		fmt.Fprintf(os.Stderr, "pcnet: %v\n\n%s", err, usage)
		return 2
	}
	args = global.Args()
	if len(args) == 0 {
		if err := tui.Run(tui.Options{Host: hostWithPort(opts.host), HTTP: opts.http}); err != nil {
			fmt.Fprintln(os.Stderr, "pcnet:", err)
			return 1
		}
		return 0
	}

	cmd := args[0]
	sub := flag.NewFlagSet(cmd, flag.ContinueOnError)
	sub.SetOutput(io.Discard)
	opts.register(sub)
	if err := sub.Parse(args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "pcnet %s: %v\n", cmd, err)
		return 2
	}
	err := runCommand(cmd, sub.Args(), opts)
	var ue errUsage
	var rep errReported
	switch {
	case err == nil:
		return 0
	case errors.As(err, &rep):
		return 1
	case errors.As(err, &ue):
		fmt.Fprintf(os.Stderr, "pcnet %s: %v\n(segítség: pcnet -h)\n", cmd, err)
		return 2
	default:
		fmt.Fprintf(os.Stderr, "pcnet %s: %v\n", cmd, err)
		return 1
	}
}

// hostWithPort a kézi címhez hozzáteszi az alapportot, ha nincs benne.
func hostWithPort(h string) string {
	if h == "" {
		return ""
	}
	if _, _, err := net.SplitHostPort(h); err != nil {
		return net.JoinHostPort(h, strconv.Itoa(proto.DefaultPort))
	}
	return h
}

// findAddr a kapcsolat címe: a kézi cím, vagy a keresés egyetlen találata.
func findAddr(host string) (string, error) {
	if host != "" {
		return hostWithPort(host), nil
	}
	devs := discover.Find(context.Background(), false, func(step string) {
		fmt.Fprintf(os.Stderr, "Keresés: %s...\n", step)
	})
	switch len(devs) {
	case 0:
		return "", errors.New("nem találtam TVCnet-et; add meg a címét: --host CÍM")
	case 1:
		fmt.Fprintf(os.Stderr, "TVCnet: %s\n", devs[0].Addr())
		return devs[0].Addr(), nil
	}
	var b strings.Builder
	b.WriteString("több TVCnet van a hálózaton, válassz egyet a --host kapcsolóval:")
	for _, d := range devs {
		fmt.Fprintf(&b, "\n  --host %s   (firmware %s)", d.Addr(), d.Firmware)
	}
	return "", errors.New(b.String())
}

// connect kapcsolódik, és egy munkamenetet ad a CLI visszahívásaival.
func connect(opts *options) (*xfer.Session, error) {
	var remote proto.Remote
	switch opts.drive {
	case "flash":
		host := opts.http
		if host == "" {
			addr, err := findAddr(opts.host)
			if err != nil {
				return nil, err
			}
			host = flash.HostOf(addr)
		}
		remote = flash.New(host)
	default:
		addr, err := findAddr(opts.host)
		if err != nil {
			return nil, err
		}
		// Egy előző parancs bontása után a TVC-nek kell egy kis idő, amíg újra vár.
		c, err := proto.Dial(addr, 15*time.Second)
		if err != nil {
			return nil, fmt.Errorf("kapcsolódás (%s): %w", addr, err)
		}
		// --drive: a TVC egy meghajtója a neve szerint (nanosd, usb, psram,
		// "256k flash"); üres vagy "tvc": az első
		if opts.drive != "" && !strings.EqualFold(opts.drive, "tvc") {
			idx := -1
			var known []string
			for i, d := range c.Info.Drives {
				known = append(known, strings.ToLower(d.Name))
				if strings.EqualFold(d.Name, opts.drive) {
					idx = i
				}
			}
			if idx < 0 {
				c.Bye()
				c.Close()
				return nil, fmt.Errorf("--drive %s: nincs ilyen meghajtó a TVC-n (van: %s, és a flash)", opts.drive,
					strings.Join(known, ", "))
			}
			if err := c.SelectDrive(idx); err != nil {
				c.Close()
				return nil, err
			}
		}
		remote = c
	}
	s, err := xfer.New(remote)
	if err != nil {
		remote.Close()
		return nil, err
	}
	s.Overwrite = opts.overwrite
	s.Notice = func(msg string) { fmt.Println(msg) }
	if term.IsTerminal(int(os.Stdin.Fd())) {
		s.Ask = askTerminal
	}
	if term.IsTerminal(int(os.Stderr.Fd())) {
		s.Progress = progressLine
	}
	return s, nil
}

// finish visszaállítja a TVC aktuális könyvtárát, elköszön és bont.
func finish(s *xfer.Session, err error) error {
	if rerr := s.Restore(); err == nil {
		err = rerr
	}
	s.C.Bye()
	s.C.Close()
	if err == nil && s.Skipped > 0 {
		err = fmt.Errorf("%d cél kimaradt, mert már létezett (felülírás: -f)", s.Skipped)
	}
	return err
}

var stdin = bufio.NewReader(os.Stdin)

// askTerminal a felülírás kérdése a terminálon.
func askTerminal(target string) xfer.Answer {
	clearProgress()
	for {
		fmt.Fprintf(os.Stderr, "%s már létezik. Felülírjam? (i = igen, n = nem, m = mindet, s = egyiket sem): ", target)
		line, err := stdin.ReadString('\n')
		if err != nil {
			return xfer.None
		}
		switch strings.ToLower(strings.TrimSpace(line)) {
		case "i", "igen":
			return xfer.Yes
		case "n", "nem":
			return xfer.No
		case "m", "mindet":
			return xfer.All
		case "s":
			return xfer.None
		}
	}
}

var progressShown bool

// progressLine egy soros folyamatjelző a hibakimeneten (csak terminálon).
func progressLine(p xfer.Progress) {
	pct := ""
	if p.Total > 0 {
		pct = fmt.Sprintf(" %3d%%", p.Done*100/p.Total)
	}
	fmt.Fprintf(os.Stderr, "\r\033[K%s: %s %d/%d byte%s", p.Op, p.Name, p.Done, p.Total, pct)
	progressShown = true
}

func clearProgress() {
	if progressShown {
		fmt.Fprint(os.Stderr, "\r\033[K")
		progressShown = false
	}
}

func runCommand(cmd string, args []string, opts *options) error {
	defer clearProgress()
	switch cmd {
	case "help":
		fmt.Print(usage)
		return nil
	case "find":
		return cmdFind(args)
	case "ls", "put", "get", "rm", "mkdir", "rmdir", "cp", "mv":
	default:
		return errUsage{"ismeretlen alparancs: " + cmd}
	}
	if err := checkArgs(cmd, args); err != nil {
		return err
	}
	s, err := connect(opts)
	if err != nil {
		return err
	}
	switch cmd {
	case "ls":
		err = cmdLs(s, args)
	case "put":
		err = cmdPut(s, args, opts.recursive)
	case "get":
		err = cmdGet(s, args, opts.recursive)
	case "rm":
		err = cmdRm(s, args, opts.recursive)
	case "mkdir":
		err = s.Mkdir(s.Abs(args[0]), false)
	case "rmdir":
		err = s.Rmdir(s.Abs(args[0]))
	case "cp", "mv":
		err = cmdCopyMove(s, args, opts.recursive, cmd == "mv")
	}
	return finish(s, err)
}

// checkArgs az argumentumok száma, kapcsolódás előtt.
func checkArgs(cmd string, args []string) error {
	n := len(args)
	switch {
	case cmd == "ls" && n > 1,
		(cmd == "put" || cmd == "get" || cmd == "rm") && n < 1,
		(cmd == "mkdir" || cmd == "rmdir") && n != 1,
		(cmd == "cp" || cmd == "mv") && n != 2:
		return errUsage{"rossz számú argumentum"}
	}
	return nil
}

func cmdFind(args []string) error {
	if len(args) != 0 {
		return errUsage{"a find-nak nincs argumentuma"}
	}
	devs := discover.Find(context.Background(), true, func(step string) {
		fmt.Fprintf(os.Stderr, "Keresés: %s...\n", step)
	})
	if len(devs) == 0 {
		return errors.New("nem találtam TVCnet-et")
	}
	for _, d := range devs {
		fmt.Printf("%-21s firmware %-8s protokoll %d   (%s)\n", d.Addr(), d.Firmware, d.Protocol, d.Source)
	}
	return nil
}

func cmdLs(s *xfer.Session, args []string) error {
	dir := s.Cwd()
	if len(args) == 1 {
		dir = s.Abs(args[0])
	}
	entries, err := s.ListDir(dir)
	if err != nil {
		return fmt.Errorf("%s: %w", dir, err)
	}
	xfer.SortEntries(entries)
	for _, e := range entries {
		if e.IsDir {
			fmt.Printf("%10s  %s/\n", "-", e.Name)
		} else {
			fmt.Printf("%10d  %s\n", e.Size, e.Name)
		}
	}
	return nil
}

// remoteDest a cél a kártyán: az abszolút útvonal, és hogy könyvtár-e.
func remoteDest(s *xfer.Session, arg string) (string, bool, error) {
	abs := s.Abs(arg)
	if strings.HasSuffix(arg, "/") {
		return abs, true, nil
	}
	isDir, err := s.IsDir(abs)
	return abs, isDir, err
}

func cmdPut(s *xfer.Session, args []string, recursive bool) error {
	srcs, dest := args, s.Cwd()
	destIsDir := true
	if len(args) > 1 {
		srcs = args[:len(args)-1]
		var err error
		if dest, destIsDir, err = remoteDest(s, args[len(args)-1]); err != nil {
			return err
		}
	}
	if !destIsDir {
		// A cél egy új név: csak egy forrás lehet.
		if len(srcs) > 1 {
			return fmt.Errorf("%s: több forrásnál a cél egy létező könyvtár legyen", dest)
		}
		st, err := os.Stat(srcs[0])
		if err != nil {
			return err
		}
		if st.IsDir() {
			if !recursive {
				return fmt.Errorf("%s: könyvtár, a feltöltéséhez -r kell", srcs[0])
			}
			return s.PutInto(srcs[0], dest)
		}
		return s.PutFile(srcs[0], dest)
	}

	taken, err := s.TakenIn(dest)
	if err != nil {
		return fmt.Errorf("%s: %w", dest, err)
	}
	var firstErr error
	for _, src := range srcs {
		st, err := os.Stat(src)
		switch {
		case err != nil:
		case st.IsDir() && !recursive:
			err = fmt.Errorf("%s: könyvtár, a feltöltéséhez -r kell", src)
		case st.IsDir():
			err = s.PutTree(src, dest)
		default:
			base := filepath.Base(src)
			name := xfer.SuggestName(base, false, taken)
			if name != names.Upper(base) {
				fmt.Printf("%s -> %s\n", base, name)
			}
			err = s.PutFile(src, xfer.Join(dest, name))
		}
		if err != nil && !errors.Is(err, xfer.ErrSkipped) {
			if errors.Is(err, xfer.ErrCanceled) {
				return err
			}
			fmt.Fprintln(os.Stderr, "pcnet put:", err)
			firstErr = cmpErr(firstErr, err)
		}
	}
	return firstErr
}

// cmpErr az első hibát jegyzi meg; ezt a parancs már kiírta.
func cmpErr(first, err error) error {
	if first == nil {
		return errReported{err}
	}
	return first
}

func cmdGet(s *xfer.Session, args []string, recursive bool) error {
	srcs, dest := args, "."
	if len(args) > 1 {
		srcs, dest = args[:len(args)-1], args[len(args)-1]
	}
	st, err := os.Stat(dest)
	destIsDir := err == nil && st.IsDir()
	if !destIsDir && len(srcs) > 1 {
		return fmt.Errorf("%s: több forrásnál a cél egy létező mappa legyen", dest)
	}
	var firstErr error
	for _, arg := range srcs {
		src := s.Abs(arg)
		isDir, err := s.IsDir(src)
		if err == nil {
			local := dest
			if destIsDir {
				local = filepath.Join(dest, xfer.BaseName(src))
			}
			switch {
			case isDir && !recursive:
				err = fmt.Errorf("%s: könyvtár, a letöltéséhez -r kell", src)
			case isDir:
				err = s.GetTree(src, local)
			default:
				err = s.GetFile(src, local)
			}
		}
		if err != nil && !errors.Is(err, xfer.ErrSkipped) {
			if errors.Is(err, xfer.ErrCanceled) {
				return err
			}
			fmt.Fprintln(os.Stderr, "pcnet get:", err)
			firstErr = cmpErr(firstErr, err)
		}
	}
	return firstErr
}

func cmdRm(s *xfer.Session, args []string, recursive bool) error {
	var firstErr error
	for _, arg := range args {
		abs := s.Abs(arg)
		isDir, err := s.IsDir(abs)
		if err == nil {
			switch {
			case isDir && !recursive:
				err = fmt.Errorf("%s: könyvtár; a tartalmával együtt: rm -r, üresen: rmdir", abs)
			case isDir:
				err = s.RemoveTree(abs)
			default:
				err = s.Delete(abs)
			}
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "pcnet rm:", err)
			firstErr = cmpErr(firstErr, err)
		}
	}
	return firstErr
}

func cmdCopyMove(s *xfer.Session, args []string, recursive, move bool) error {
	src := s.Abs(args[0])
	srcIsDir, err := s.IsDir(src)
	if err != nil {
		return err
	}
	dst, dstIsDir, err := remoteDest(s, args[1])
	if err != nil {
		return err
	}
	if dstIsDir {
		dst = xfer.Join(dst, xfer.BaseName(src))
	}
	switch {
	case srcIsDir && !recursive:
		return fmt.Errorf("%s: könyvtár, -r kell", src)
	case srcIsDir && move:
		return s.MoveTree(src, dst)
	case srcIsDir:
		return s.CopyTree(src, dst)
	case move:
		return s.MoveFile(src, dst)
	}
	return s.CopyFile(src, dst)
}
