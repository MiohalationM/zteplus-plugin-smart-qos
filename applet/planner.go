package applet

import (
	"fmt"
	"strconv"
	"strings"
)

type Leaf struct {
	Dev   string
	Minor int
}
type Plan struct {
	TC, Rules [][]string
	Leaves    []Leaf
}
type Caps struct {
	All, Bulk   bool
	FQ          int
	NoLength    bool `json:"NoLength,omitempty"`
	NoDSCP      bool `json:"NoDSCP,omitempty"`
	NoMAC       bool `json:"NoMAC,omitempty"`
	NoMultiport bool `json:"NoMultiport,omitempty"`
}

const prefix = "ZTEPLUS_QOS_"

func mark(n int) string { return fmt.Sprintf("0x%02x000000/0xff000000", n) }
func BuildPlan(c Config, wan string, cap Caps) Plan {
	var p Plan
	if !c.Enabled || c.Mode == "tcp_only" {
		return p
	}
	for _, down := range []bool{false, true} {
		dev, def, root, chain, ip, base, bw := wan, "20", "1", prefix+"UP", "-s", 64, c.Up
		jump := "-o " + wan
		if down {
			if c.Mode != "both" {
				break
			}
			dev, def, root, chain, ip, base, bw = c.LAN, "5", "2", prefix+"DN", "-d", 128, c.Down
			jump = "-i " + wan + " -o " + dev
		}
		total := bw * (100 - c.Reserve) * 10
		tc := func(s string) { p.TC = append(p.TC, strings.Fields(strings.ReplaceAll(s, "@", "dev "+dev))) }
		tc("qdisc add @ root handle 1: htb default " + def)
		class := func(parent, id string, rate, ceil, prio int) {
			tc(fmt.Sprintf("class add @ parent 1:%s classid 1:%s htb rate %dkbit ceil %dkbit prio %d", parent, id, rate, ceil, prio))
		}
		if down {
			tc("class add @ parent 1: classid 1:5 htb rate 2500mbit ceil 2500mbit prio 0")
			p.Leaves = append(p.Leaves, Leaf{dev, 5})
		}
		class("", root, total, total, 0)
		proto := "all"
		if !cap.All {
			proto = "ip"
		}
		leaf := func(id, m, r, l, prio int) {
			s := strconv.Itoa(id)
			class(root, s, r, l, prio)
			p.Leaves = append(p.Leaves, Leaf{dev, id})
			tc("filter add @ parent 1: protocol " + proto + " prio 1 handle " + mark(m) + " fw flowid 1:" + s)
		}
		rule := func(s string) { p.Rules = append(p.Rules, strings.Fields(s)) }
		rule("-N " + chain)
		// MARK continues traversal. Return immediately after each matching classifier.
		match := func(expr string, m int) {
			s := "-A " + chain + " " + expr + " -j "
			rule(s + "MARK --set-xmark " + mark(m))
			if expr != "" {
				rule(s + "RETURN")
			}
		}
		for i, d := range c.Devices {
			if !d.Enabled || d.IP == "" || (d.TCP > 0 && d.Up == 0 && d.Down == 0 && d.Priority == "normal") {
				continue
			}
			limit := d.Up
			if down {
				limit = d.Down
			}
			prio := map[string]int{"high": 0, "normal": 1, "low": 2}[d.Priority]
			m := (prio + 1) * 16
			if limit > 0 {
				m = base + i
				ceil := min(total, limit*1000)
				leaf(100+i, m, min(total/100, ceil), ceil, prio)
			}
			expr := ip + " " + d.IP
			if !down && d.MAC != "" {
				expr += " -i " + c.LAN
				if !cap.NoMAC {
					expr += " -m mac --mac-source " + d.MAC
				}
			}
			match(expr, m)
		}
		leaf(10, 16, total*35/100, total, 0)
		leaf(20, 32, total/2, total, 1)
		leaf(30, 48, total*15/100, total*85/100, 2)
		if c.ACK {
			match("-p icmp", 16)
			if !cap.NoMultiport {
				match("-p udp -m multiport --ports 53", 16)
				match("-p tcp -m multiport --ports 53", 16)
			} else {
				for _, s := range []string{"-p udp --dport 53", "-p udp --sport 53", "-p tcp --dport 53", "-p tcp --sport 53"} {
					match(s, 16)
				}
			}
			if !cap.NoLength {
				match("-p tcp --tcp-flags SYN SYN -m length --length 0:128", 16)
				match("-p tcp --tcp-flags ACK,SYN,FIN,RST ACK -m length --length 0:100", 16)
			} else {
				match("-p tcp --tcp-flags FIN,SYN,RST,ACK SYN", 16)
			}
		}
		if c.DSCP {
			if !cap.NoDSCP {
				for _, d := range []string{"46", "32", "40", "48"} {
					match("-m dscp --dscp "+d, 16)
				}
			}
			if !cap.NoMultiport {
				if !cap.NoLength {
					match("-p udp -m multiport --ports 3478:3481,5060,27000:27100 -m length --length 0:512", 16)
				} else {
					match("-p udp -m multiport --ports 3478:3481,5060,27000:27100", 16)
				}
			}
		}
		if c.Bulk && cap.Bulk {
			match("-m connbytes --connbytes 10485761: --connbytes-dir both --connbytes-mode bytes", 48)
		}
		match("", 32)
		rule("-A FORWARD " + jump + " -j " + chain)
	}
	return p
}
