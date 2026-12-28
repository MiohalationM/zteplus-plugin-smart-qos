package applet

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"
)

func (a *app) hasTCP() bool {
	a.Lock()
	defer a.Unlock()
	if a.cfg.Enabled {
		for _, d := range a.cfg.Devices {
			if d.Enabled && d.TCP > 0 {
				return true
			}
		}
	}
	return false
}

// Called under both locks. On an unreadable table release the old gate and
// report the failure separately from the state of the bandwidth queues.
func (a *app) syncTCP(c Config, wan string) error {
	counts := make(map[string]int)
	for _, d := range c.Devices {
		if d.Enabled && d.TCP > 0 && d.IP != "" {
			counts[d.IP] = 0
		}
	}
	if len(counts) == 0 && len(a.tcpCounts) == 0 && a.tcpError == "" {
		return nil
	}
	a.tcpError = ""
	if len(counts) > 0 && (a.count == nil || a.count(c.LAN, counts) != nil) {
		a.tcpError = "无法读取连接跟踪，已暂停 TCP 并发限制"
		counts = nil
	}
	a.tcpCounts = counts
	if err := a.e.syncGate(c, wan, counts); err != nil {
		if isMissingMatchErr(err) {
			a.tcpError = "内核缺少匹配模块（如 mac/state），无法启用按 MAC 的 TCP 并发限制"
		} else {
			a.tcpError = "TCP 规则同步失败，正在重试"
		}
	}
	if a.tcpError != "" {
		return errors.New(a.tcpError)
	}
	return nil
}

const tcpChain = prefix + "TCP"

// Only intercept initial outbound SYNs. Both L2 and L3 must match, so an
// expired lease cannot block the next client before the next sample.
func (e *Engine) syncGate(c Config, wan string, counts map[string]int) error {
	out, err := e.ipt("-S")
	if err != nil {
		return err
	}
	jump := []string{"FORWARD", "-i", c.LAN, "-o", wan, "-p", "tcp", "-m", "tcp", "--tcp-flags",
		"FIN,SYN,RST,ACK", "SYN", "-m", "state", "--state", "NEW", "-j", tcpChain}
	var rules [][]string
	for _, d := range c.Devices {
		if d.Enabled && d.TCP > 0 && counts[d.IP] >= d.TCP {
			rules = append(rules, []string{"-A", tcpChain, "-s", d.IP + "/32", "-m", "mac", "--mac-source", strings.ToUpper(d.MAC), "-j", "DROP"})
		}
	}
	var current, want []string
	for _, line := range strings.Split(out, "\n") {
		// xtables versions print MACs in different cases. Do not fold
		// interface names or alter the original listing used for deletion.
		if strings.HasPrefix(line, "-A "+tcpChain+" ") {
			args := strings.Fields(line)
			if len(args) == 10 && args[6] == "--mac-source" {
				args[7] = strings.ToUpper(args[7])
				line = strings.Join(args, " ")
			}
		}
		if line == "-N "+tcpChain || strings.HasPrefix(line, "-A "+tcpChain+" ") || strings.HasSuffix(line, " -j "+tcpChain) {
			current = append(current, line)
		}
	}
	if len(rules) > 0 {
		want = append(want, "-N "+tcpChain, "-A "+strings.Join(jump, " "))
		for _, r := range rules {
			want = append(want, strings.Join(r, " "))
		}
	}
	if slices.Equal(current, want) {
		return nil
	}
	if err := e.removeChain(out, tcpChain); err != nil || len(want) == 0 {
		return err
	}
	if _, err = e.ipt("-N", tcpChain); err != nil {
		return err
	}
	cleanupHalf := func() {
		_, _ = e.ipt("-F", tcpChain)
		_, _ = e.ipt("-X", tcpChain)
	}
	for _, r := range rules {
		if _, err = e.ipt(r...); err != nil {
			cleanupHalf()
			return err
		}
	}
	if _, err = e.ipt(append([]string{"-I"}, jump...)...); err != nil {
		cleanupHalf()
		return err
	}
	return nil
}

// Stream the full conntrack table. read() is intentionally capped at 256 KiB
// for small proc files, which would undercount busy download clients.
func countTCP(lan string, counts map[string]int) error {
	link, err := net.InterfaceByName(lan)
	if err != nil {
		return err
	}
	addrs, err := link.Addrs()
	if err != nil {
		return err
	}
	var local []netip.Prefix
	for _, a := range addrs {
		if p, err := netip.ParsePrefix(a.String()); err == nil && p.Addr().Is4() {
			local = append(local, p)
		}
	}
	if len(local) == 0 {
		return errors.New("LAN 缺少 IPv4 地址")
	}
	f, err := os.Open("/proc/net/nf_conntrack")
	if err != nil {
		return err
	}
	defer f.Close()
	return scanTCP(f, local, counts)
}

// Count original-direction IPv4 handshakes and established sessions only.
// Never attribute the reply tuple, UDP, or closing sockets to a client.
func scanTCP(r io.Reader, local []netip.Prefix, counts map[string]int) error {
	sc := bufio.NewScanner(r)
lines:
	for sc.Scan() {
		tcp, active := false, false
		var src string
		for f := range bytes.FieldsSeq(sc.Bytes()) {
			switch string(f) {
			case "tcp":
				tcp = true
			case "SYN_SENT", "SYN_RECV", "ESTABLISHED":
				active = true
			case "ipv6", "udp":
				continue lines
			}
			if ip, ok := bytes.CutPrefix(f, []byte("src=")); ok {
				if !tcp || !active || src != "" {
					continue lines
				}
				if _, ok := counts[string(ip)]; !ok {
					continue lines
				}
				src = string(ip)
			} else if ip, ok := bytes.CutPrefix(f, []byte("dst=")); ok {
				dst, err := netip.ParseAddr(string(ip))
				if src == "" || err != nil || !dst.Is4() {
					continue lines
				}
				for _, p := range local {
					if p.Contains(dst) {
						continue lines
					}
				}
				counts[src]++
				continue lines
			}
		}
	}
	return sc.Err()
}
