// SPDX-License-Identifier: GPL-3.0-or-later

// Package discover megkeresi a TVCnet modulokat a helyi hálózaton.
//
// A sorrend (a protokoll leírás 3. fejezete), amíg valamelyik lépés talál:
//
//  1. mDNS szolgáltatás keresés: _tvcnet._tcp.local;
//  2. a tvcnet.local név, szintén mDNS-sel;
//  3. a tvcnet név az operációs rendszer feloldójával (a router DHCP neve);
//  4. a helyi /24-es hálózatok minden címe.
//
// Minden jelöltet a GET http://<cím>/api/id ellenőriz: TVCnet, ha a válasz
// JSON-jában "device":"TVCnet" áll. A PCnet portja a JSON "listen" mezője.
package discover

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"sort"
	"strconv"
	"sync"
	"time"
)

// Device egy megtalált TVCnet.
type Device struct {
	IP       string // a TVCnet IP címe
	HTTPPort int    // a weboldal portja (az /api/id itt van)
	Listen   int    // a PCnet (LISTEN) portja
	Firmware string
	Protocol int
	Source   string // melyik lépés találta (mdns, tvcnet.local, tvcnet, /24)
}

// Addr a PCnet kapcsolat címe (gép:port).
func (d Device) Addr() string {
	return net.JoinHostPort(d.IP, strconv.Itoa(d.Listen))
}

// idReply az /api/id válasza, pl.
// {"device":"TVCnet","protocol":3,"firmware":"v1.2.0","listen":6464}
type idReply struct {
	Device   string `json:"device"`
	Protocol int    `json:"protocol"`
	Firmware string `json:"firmware"`
	Listen   int    `json:"listen"`
}

// CheckID megkérdezi a host (cím vagy cím:port) /api/id végpontját.
// Hibát ad, ha nem válaszol, vagy a válasz nem egy TVCnet-é.
func CheckID(ctx context.Context, host string, timeout time.Duration) (Device, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+host+"/api/id", nil)
	if err != nil {
		return Device{}, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return Device{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Device{}, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		return Device{}, err
	}
	var r idReply
	if err := json.Unmarshal(body, &r); err != nil || r.Device != "TVCnet" {
		return Device{}, fmt.Errorf("nem TVCnet válasz")
	}
	ip, port, err := net.SplitHostPort(host)
	if err != nil {
		ip, port = host, "80"
	}
	d := Device{IP: ip, Firmware: r.Firmware, Protocol: r.Protocol, Listen: r.Listen}
	d.HTTPPort, _ = strconv.Atoi(port)
	if d.Listen == 0 {
		d.Listen = 6464
	}
	return d, nil
}

// Find a lépéseket sorban végigjárja. all = false: az első találó lépés után
// megáll; all = true: minden lépést lefuttat (a "find" alparancs). A
// progress (ha nem nil) minden lépés előtt egy rövid leírást kap.
func Find(ctx context.Context, all bool, progress func(string)) []Device {
	type step struct {
		name string
		run  func(context.Context) []string // jelöltek: "cím:port" (HTTP)
	}
	steps := []step{
		{"mDNS szolgáltatás (_tvcnet._tcp)", func(ctx context.Context) []string {
			return mdnsService(ctx, 1500*time.Millisecond)
		}},
		{"tvcnet.local (mDNS)", func(ctx context.Context) []string {
			return withPort(mdnsHost(ctx, "tvcnet.local", 1500*time.Millisecond), 80)
		}},
		{"tvcnet (a router névfeloldása)", func(ctx context.Context) []string {
			ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			ips, _ := net.DefaultResolver.LookupIPAddr(ctx, "tvcnet")
			var out []string
			for _, ip := range ips {
				if v4 := ip.IP.To4(); v4 != nil {
					out = append(out, v4.String())
				}
			}
			return withPort(out, 80)
		}},
		{"a helyi /24-es hálózatok", func(ctx context.Context) []string {
			return withPort(localSubnets(), 80)
		}},
	}
	var found []Device
	seen := map[string]bool{}
	for _, s := range steps {
		if ctx.Err() != nil {
			break
		}
		if progress != nil {
			progress(s.name)
		}
		cands := s.run(ctx)
		// A /24 esetén ez 254 kérés: párhuzamosan, rövid időkorláttal.
		timeout := 2 * time.Second
		if len(cands) > 16 {
			timeout = 400 * time.Millisecond
		}
		devs := checkAll(ctx, cands, timeout)
		n := 0
		for _, d := range devs {
			if seen[d.IP] {
				continue
			}
			seen[d.IP] = true
			d.Source = s.name
			found = append(found, d)
			n++
		}
		if n > 0 && !all {
			break
		}
	}
	return found
}

func withPort(ips []string, port int) []string {
	out := make([]string, len(ips))
	for i, ip := range ips {
		out[i] = net.JoinHostPort(ip, strconv.Itoa(port))
	}
	return out
}

// checkAll az összes jelöltet ellenőrzi, egyszerre legfeljebb 64-et.
func checkAll(ctx context.Context, cands []string, timeout time.Duration) []Device {
	var (
		mu  sync.Mutex
		wg  sync.WaitGroup
		out []Device
	)
	sem := make(chan struct{}, 64)
	for _, c := range cands {
		wg.Add(1)
		sem <- struct{}{}
		go func(host string) {
			defer wg.Done()
			defer func() { <-sem }()
			if d, err := CheckID(ctx, host, timeout); err == nil {
				mu.Lock()
				out = append(out, d)
				mu.Unlock()
			}
		}(c)
	}
	wg.Wait()
	sort.Slice(out, func(i, j int) bool { return out[i].IP < out[j].IP })
	return out
}

// localSubnets a bekapcsolt, nem loopback IPv4 interfészek /24-es
// hálózatainak minden címe (x.y.z.1 - x.y.z.254), a saját cím nélkül.
func localSubnets() []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	nets := map[[3]byte]bool{}
	own := map[string]bool{}
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			v4 := ipn.IP.To4()
			if v4 == nil || v4.IsLinkLocalUnicast() {
				continue
			}
			nets[[3]byte{v4[0], v4[1], v4[2]}] = true
			own[v4.String()] = true
		}
	}
	var out []string
	for n := range nets {
		for i := 1; i <= 254; i++ {
			ip := net.IPv4(n[0], n[1], n[2], byte(i)).String()
			if !own[ip] {
				out = append(out, ip)
			}
		}
	}
	return out
}
