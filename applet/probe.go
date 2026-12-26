package applet

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
)

type Device struct{ IP, MAC, Name string }

func read(path string) string {
	f, e := os.Open(path)
	if e != nil {
		return ""
	}
	defer f.Close()
	b, _ := io.ReadAll(io.LimitReader(f, 256<<10))
	return string(b)
}
func route(s, lan string) string {
	best := int64(1 << 62)
	var wan string
	for _, line := range strings.Split(s, "\n") {
		a := strings.Fields(line)
		if len(a) < 8 || a[0] == lan || !wanOK(a[0]) || a[1] != "00000000" || a[7] != "00000000" {
			continue
		}
		flags, _ := strconv.ParseUint(a[3], 16, 32)
		m, e := strconv.ParseInt(a[6], 10, 32)
		if flags&1 != 0 && e == nil && m < best {
			best = m
			wan = a[0]
		}
	}
	return wan
}
func devices(lan string) []Device {
	names := map[string]string{}
	for _, path := range []string{"/tmp/dhcp.leases", "/var/lib/misc/dnsmasq.leases", "/var/tmp/udhcpd.leases", "/var/lib/misc/udhcpd.leases"} {
		s := read(path)
		if strings.ContainsRune(s, 0) {
			// BusyBox udhcpd: 8-byte timestamp followed by 36-byte leases.
			for b := []byte(s); len(b) >= 44; b = b[36:] {
				r := b[8:44]
				if binary.BigEndian.Uint32(r) > 0 {
					names[net.HardwareAddr(r[8:14]).String()] = strings.TrimRight(string(r[14:34]), "\x00")
				}
			}
		} else {
			for _, l := range strings.Split(s, "\n") {
				f := strings.Fields(l)
				if len(f) >= 4 && f[3] != "*" && validMAC(f[1]) && private(f[2]) {
					names[strings.ToLower(f[1])] = f[3]
				}
			}
		}
	}
	ds := []Device{}
	for _, l := range strings.Split(read("/proc/net/arp"), "\n") {
		f := strings.Fields(l)
		if len(f) != 6 || f[5] != lan {
			continue
		}
		// Complete neighbours include permanent/static entries (0x6).
		flags, err := strconv.ParseUint(f[2], 0, 32)
		if err == nil && flags&2 != 0 && private(f[0]) && validMAC(f[3]) {
			m := strings.ToLower(f[3])
			ds = append(ds, Device{f[0], m, names[m]})
		}
	}
	return ds
}
func resolve(c Config, ds []Device) Config {
	c.Devices = append([]DeviceRule{}, c.Devices...)
	// The saved IP of a MAC rule is only a hint for the editor. Reusing it
	// offline could throttle whoever acquired that lease next.
	ips, owners := map[string]string{}, map[string]string{}
	for _, d := range ds {
		mac := strings.ToLower(d.MAC)
		if prev, ok := ips[mac]; ok && prev != d.IP {
			ips[mac] = ""
		} else {
			ips[mac] = d.IP
		}
		if prev, ok := owners[d.IP]; ok && prev != mac {
			owners[d.IP] = ""
		} else {
			owners[d.IP] = mac
		}
	}
	for _, d := range c.Devices {
		if d.Enabled && d.MAC == "" {
			owners[d.IP] = "" // an explicit IP-only rule already owns this address
		}
	}
	for i, d := range c.Devices {
		if d.MAC == "" {
			continue
		}
		mac := strings.ToLower(d.MAC)
		ip := ips[mac]
		if owners[ip] != mac {
			ip = ""
		}
		c.Devices[i].IP = ip
	}
	return c
}
func interfaces() []string {
	var names []string
	entries, _ := os.ReadDir("/sys/class/net")
	for _, v := range entries {
		if iface.MatchString(v.Name()) && v.Name() != "lo" {
			names = append(names, v.Name())
		}
	}
	return names
}
func parseFFEInfo(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return "状态未知"
	}
	var ver string
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		for _, pfx := range []string{"version:", "ffe version:", "version :"} {
			if strings.HasPrefix(line, pfx) {
				if v := strings.TrimSpace(strings.TrimPrefix(line, pfx)); v != "" {
					ver = v
				}
			}
		}
	}
	var state string
	for _, k := range []string{"npu enable", "npu_enable", "ffe enable", "ffe_enable", "ffe status"} {
		for _, sep := range []string{": ", ":", "=", " "} {
			for _, v := range []string{"disabled", "off", "0", "enabled", "on", "1"} {
				if strings.Contains(s, k+sep+v) {
					if v == "1" || v == "on" || v == "enabled" {
						state = "已启用"
					} else {
						state = "未启用"
					}
					break
				}
			}
			if state != "" {
				break
			}
		}
		if state != "" {
			break
		}
	}
	switch {
	case ver != "" && state != "":
		return ver + " · " + state
	case ver != "":
		return ver + " · 驱动在线"
	case state != "":
		return state
	default:
		return "驱动可读，状态未知"
	}
}

func ffe() string {
	return parseFFEInfo(read("/proc/zte/sys/ffe/ffeinfo"))
}

type Result struct {
	Min, Avg, Max, Jitter float64
	Count                 int
}

func latency(ctx context.Context, target string, dial func(context.Context, string, string) (net.Conn, error)) (Result, error) {
	var r Result
	if target == "" {
		target = "223.5.5.5:53"
	}
	if target != "223.5.5.5:53" && target != "119.29.29.29:53" {
		return r, errors.New("请选择指定的 DNS 目标")
	}
	ctx, cancel := context.WithTimeout(ctx, 2300*time.Millisecond)
	defer cancel()
	var last float64
	for i := 0; i < 6; i++ {
		start := time.Now()
		sub, stop := context.WithTimeout(ctx, 360*time.Millisecond)
		conn, e := dial(sub, "tcp4", target)
		v := float64(time.Since(start)) / 1e6
		stop()
		if e != nil {
			continue
		}
		conn.Close()
		if r.Count == 0 {
			r.Min = v
		} else {
			r.Jitter += math.Abs(v - last)
		}
		last = v
		r.Min = min(r.Min, v)
		r.Max = max(r.Max, v)
		r.Avg += v
		r.Count++
	}
	if r.Count == 0 {
		return r, errors.New("目标未响应")
	}
	r.Avg /= float64(r.Count)
	r.Jitter /= float64(max(1, r.Count-1))
	return r, nil
}
