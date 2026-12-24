package applet

import (
	"regexp"
	"strconv"
	"strings"
)

type Queue struct {
	Dev, ID                     string
	Bytes, Packets, Drops, Over uint64
	Bps                         float64
}

var sent = regexp.MustCompile(`Sent\s+(\d+) bytes\s+(\d+) pkt.*?dropped\s+(\d+),\s*overlimits\s+(\d+)`)
var speed = regexp.MustCompile(`(?im)^\s*rate\s+([\d.]+)([kmg]?)bit\s+\d+pps`)

func stats(dev, out string) []Queue {
	var qs []Queue
	for _, block := range strings.Split(out, "class htb ")[1:] {
		f := strings.Fields(block)
		m := sent.FindStringSubmatch(block)
		if m == nil {
			continue
		}
		n := func(i int) uint64 { v, _ := strconv.ParseUint(m[i], 10, 64); return v }
		q := Queue{dev, f[0], n(1), n(2), n(3), n(4), 0}
		if r := speed.FindStringSubmatch(block); r != nil {
			v, _ := strconv.ParseFloat(r[1], 64)
			q.Bps = v * map[string]float64{"": 1, "k": 1e3, "m": 1e6, "g": 1e9}[strings.ToLower(r[2])]
		}
		qs = append(qs, q)
	}
	return qs
}
