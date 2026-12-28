// SPDX-License-Identifier: GPL-3.0-or-later

// Package flash a TVCnet saját fájltárolója (a modul flash-e) a PC felől, a
// TVCnet weboldalának API-ján (HTTP, a 80-as porton). A TVC nélkül is
// működik: elég, ha a TVCnet be van kapcsolva és a hálózaton van.
//
// Az API (a TVCnet firmware web_ui.cpp-je):
//
//	GET  /api/files                {"ok":1,"total":N,"free":N,"files":[{"n":"NÉV","s":méret},...]}
//	GET  /api/file?name=NÉV        a fájl byte-jai
//	PUT  /api/file/NÉV             a fájl byte-jai a törzsben (egy létezőt felülír); a v0.4.1-től
//	POST /api/file/delete          name=NÉV
//
// A tároló egy mappa 8.3-as, nagybetűs nevekkel. A Client a proto.Remote
// felületet adja, így az xfer csomag ugyanúgy kezeli, mint a NanoSD-t: a
// letöltött fájlt a memóriában tartja és darabokban adja, a feltöltöttet
// összegyűjti, és a WriteClose-nál egyben küldi el. A CRC-t a PC maga
// számolja (a HTTP átvitelt a TCP ellenőrzi).
package flash

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/Deybacsi/tvcnet-tools/pcnet/pc/internal/proto"
)

// chunk egy Read/Write darab mérete (csak a folyamatjelzőhöz számít).
const chunk = 4096

// Client a TVCnet flash-e egy címen.
type Client struct {
	base string // pl. "http://192.168.0.10"
	hc   *http.Client

	Total, Free uint32 // a legutóbbi List után

	rdata []byte // a megnyitott (letöltött) fájl
	rpos  int
	wname string // az írásra nyitott fájl neve
	wdata []byte
}

// New egy kliens a TVCnet weboldalához: host "gép" vagy "gép:port" (alapból 80).
func New(host string) *Client {
	if _, _, err := net.SplitHostPort(host); err != nil {
		host = net.JoinHostPort(strings.Trim(host, "[]"), "80")
	}
	return &Client{base: "http://" + host, hc: &http.Client{Timeout: 30 * time.Second}}
}

// HostOf a PCnet címéből (gép:port) a gép neve, a weboldal címéhez.
func HostOf(addr string) string {
	if h, _, err := net.SplitHostPort(addr); err == nil {
		return h
	}
	return addr
}

// name egy útvonal neve a tárolón: csak a gyökérben lehet fájl.
func name(p string) (string, error) {
	p = strings.ToUpper(path.Clean("/" + p))
	dir, base := path.Split(p)
	if dir != "/" || base == "" {
		return "", &proto.StatusError{Status: proto.NotSupported}
	}
	return base, nil
}

// statusErr a HTTP válasz hibakódja a PCnet állapotaira fordítva.
func statusErr(resp *http.Response) error {
	text, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	switch resp.StatusCode {
	case http.StatusNotFound:
		return &proto.StatusError{Status: proto.NotFound}
	case http.StatusConflict:
		return &proto.StatusError{Status: proto.Busy}
	case http.StatusRequestEntityTooLarge:
		return &proto.StatusError{Status: proto.Full}
	case http.StatusBadRequest:
		return &proto.StatusError{Status: proto.BadName}
	}
	return fmt.Errorf("TVCnet flash: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(text)))
}

// listing a /api/files válasza.
type listing struct {
	OK    int    `json:"ok"`
	Total uint32 `json:"total"`
	Free  uint32 `json:"free"`
	Files []struct {
		N string `json:"n"`
		S uint32 `json:"s"`
	} `json:"files"`
}

// List a tároló fájljai (a Total és a Free is frissül).
func (c *Client) List() ([]proto.Entry, error) {
	resp, err := c.hc.Get(c.base + "/api/files")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, statusErr(resp)
	}
	var l listing
	if err := json.NewDecoder(resp.Body).Decode(&l); err != nil {
		return nil, fmt.Errorf("TVCnet flash: hibás lista: %w", err)
	}
	if l.OK == 0 {
		return nil, errors.New("TVCnet flash: nincs fájlrendszer a flash-en")
	}
	c.Total, c.Free = l.Total, l.Free
	out := make([]proto.Entry, 0, len(l.Files))
	for _, f := range l.Files {
		out = append(out, proto.Entry{Name: f.N, Size: f.S})
	}
	return out, nil
}

func (c *Client) exists(n string) (bool, error) {
	list, err := c.List()
	if err != nil {
		return false, err
	}
	for _, e := range list {
		if e.Name == n {
			return true, nil
		}
	}
	return false, nil
}

// Pwd: mindig a gyökér.
func (c *Client) Pwd() (string, error) { return "/", nil }

// Cd: csak a gyökér van.
func (c *Client) Cd(p string) error {
	if q := path.Clean("/" + p); q != "/" {
		return &proto.StatusError{Status: proto.NotFound}
	}
	return nil
}

// Mkdir, Rmdir: a tárolón nincs könyvtár.
func (c *Client) Mkdir(string) error { return &proto.StatusError{Status: proto.NotSupported} }
func (c *Client) Rmdir(string) error { return &proto.StatusError{Status: proto.NotSupported} }

// Delete egy fájl törlése.
func (c *Client) Delete(p string) error {
	n, err := name(p)
	if err != nil {
		return err
	}
	resp, err := c.hc.PostForm(c.base+"/api/file/delete", url.Values{"name": {n}})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return statusErr(resp)
	}
	return nil
}

// ReadOpen letölti a fájlt; a méretét adja.
func (c *Client) ReadOpen(p string) (uint32, error) {
	n, err := name(p)
	if err != nil {
		return 0, err
	}
	resp, err := c.hc.Get(c.base + "/api/file?name=" + url.QueryEscape(n))
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, statusErr(resp)
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, err
	}
	c.rdata, c.rpos = data, 0
	return uint32(len(data)), nil
}

// Read a következő darab; üres: vége.
func (c *Client) Read() ([]byte, error) {
	end := min(c.rpos+chunk, len(c.rdata))
	d := c.rdata[c.rpos:end]
	c.rpos = end
	return d, nil
}

// ReadClose: a letöltött byte-ok CRC-je.
func (c *Client) ReadClose() (uint16, error) {
	crc := proto.CRC16(c.rdata)
	c.rdata = nil
	return crc, nil
}

// WriteOpen egy fájl írásának kezdete (a feltöltés a WriteClose-nál megy).
func (c *Client) WriteOpen(p string, overwrite bool, size uint32) error {
	n, err := name(p)
	if err != nil {
		return err
	}
	if !overwrite {
		ex, err := c.exists(n)
		if err != nil {
			return err
		}
		if ex {
			return &proto.StatusError{Status: proto.Exists}
		}
	}
	c.wname, c.wdata = n, make([]byte, 0, size)
	return nil
}

// MaxWrite egy Write darab legnagyobb mérete.
func (c *Client) MaxWrite() int { return chunk }

// Write a darab a gyűjtött fájl végére.
func (c *Client) Write(data []byte) error {
	if c.wname == "" {
		return &proto.StatusError{Status: proto.NotOpen}
	}
	c.wdata = append(c.wdata, data...)
	return nil
}

// WriteClose feltölti a fájlt; a feltöltött byte-ok CRC-jét adja.
func (c *Client) WriteClose() (uint16, error) {
	n, data := c.wname, c.wdata
	c.wname, c.wdata = "", nil
	if n == "" {
		return 0, &proto.StatusError{Status: proto.NotOpen}
	}
	req, err := http.NewRequest(http.MethodPut, c.base+"/api/file/"+url.PathEscape(n), bytes.NewReader(data))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := c.hc.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return 0, errors.New("TVCnet flash: a feltöltéshez újabb firmware kell (v0.4.1 vagy későbbi)")
	}
	if resp.StatusCode/100 != 2 {
		return 0, statusErr(resp)
	}
	return proto.CRC16(data), nil
}

// Copy: a tároló nem másol, a PC-nek kell (le- és feltöltés).
func (c *Client) Copy(string, string, bool) error {
	return &proto.StatusError{Status: proto.NotSupported}
}

// StripsCas: a .CAS fájlok a fejlécükkel együtt jönnek.
func (c *Client) StripsCas() bool { return false }

// Bye, Close: nincs tartós kapcsolat.
func (c *Client) Bye() error   { return nil }
func (c *Client) Close() error { return nil }
