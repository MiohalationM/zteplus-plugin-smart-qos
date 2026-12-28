package applet

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

type Runner func(string, ...string) (string, error)
type Engine struct {
	Run    Runner
	Attach func(Leaf) bool
	Path   string
	Caps   Caps
}

func resolveTool(name string) string {
	var paths []string
	switch name {
	case "tc":
		paths = []string{"/bin/tc", "/sbin/tc", "/usr/sbin/tc", "/kmodule/bin/tc"}
	case "iptables":
		paths = []string{"/bin/iptables", "/sbin/iptables", "/usr/sbin/iptables"}
	}
	for _, s := range paths {
		if _, e := os.Stat(s); e == nil {
			return s
		}
	}
	return name
}

func runner(name string, a ...string) (string, error) {
	name = resolveTool(name)
	ctx, cancel := context.WithTimeout(context.Background(), 2500*time.Millisecond)
	defer cancel()
	b, e := exec.CommandContext(ctx, name, a...).CombinedOutput()
	if e != nil {
		op := ""
		if len(a) > 0 {
			op = a[0]
		}
		return string(b), fmt.Errorf("%s %s: %w %.180s", name, op, e, b)
	}
	return string(b), nil
}
func (e *Engine) ipt(a ...string) (string, error) {
	return e.Run("iptables", append([]string{"-t", "mangle"}, a...)...)
}
func (e *Engine) owned(dev string) (bool, error) {
	out, err := e.Run("tc", "qdisc", "show", "dev", dev)
	if strings.Contains(out, "Cannot find device") || strings.Contains(out, "No such device") {
		return false, nil
	}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) >= 4 && strings.Join(f[:4], " ") == "qdisc htb 1: root" {
			return true, err
		}
	}
	return false, err
}

// Only remove exact jumps to chains owned by this plugin. ZTE's legacy
// iptables requires replaying rule specs instead of deleting by number.
func (e *Engine) removeChain(out, chain string) error {
	exists := false
	for _, s := range strings.Split(out, "\n") {
		if s == "-N "+chain {
			exists = true
		}
		if (strings.HasPrefix(s, "-A FORWARD ") || strings.HasPrefix(s, "-A POSTROUTING ")) && strings.HasSuffix(s, " -j "+chain) {
			a := strings.Fields(s)
			a[0] = "-D"
			if _, err := e.ipt(a...); err != nil {
				return err
			}
		}
	}
	if exists {
		for _, op := range []string{"-F", "-X"} {
			if _, err := e.ipt(op, chain); err != nil {
				return err
			}
		}
	}
	return nil
}

func (e *Engine) Flush() error {
	var errs []error
	// A corrupt qdisc ownership record must not leave a TCP gate active.
	out, err := e.ipt("-S")
	if err == nil {
		for _, suffix := range []string{"TCP", "UP", "DN", "LOCAL"} {
			errs = append(errs, e.removeChain(out, prefix+suffix))
		}
	} else {
		errs = append(errs, err)
	}
	data, err := os.ReadFile(e.Path)
	var devs []string
	if err == nil {
		if err = json.Unmarshal(data, &devs); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	for _, d := range devs {
		if !iface.MatchString(d) {
			return errors.New("接口记录损坏")
		}
		ok, err := e.owned(d)
		if err == nil && ok {
			_, err = e.Run("tc", "qdisc", "del", "dev", d, "root")
		}
		errs = append(errs, err)
	}
	if err = errors.Join(errs...); err != nil {
		return err
	}
	if err = os.Remove(e.Path); os.IsNotExist(err) {
		return nil
	}
	return err
}
func (e *Engine) Apply(c Config, wan string) (err error) {
	if err = c.validate(); err != nil {
		return errors.Join(err, e.Flush())
	}
	if c.Enabled && (!wanOK(wan) || wan == c.LAN) {
		return errors.Join(errors.New("未找到有效 WAN"), e.Flush())
	}
	if err = e.Flush(); err != nil || !c.Enabled {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, e.Flush())
		}
	}()
	e.Caps = Caps{All: true, Bulk: c.Bulk}
	p := BuildPlan(c, wan, e.Caps)
	var devs []string
	for _, a := range p.TC {
		if a[0] == "qdisc" {
			dev := a[3]
			owned, x := e.owned(dev)
			if x != nil {
				return x
			}
			if owned {
				return errors.New("已有其他 HTB 根队列，拒绝接管")
			}
		}
		if a[0] == "filter" && !e.Caps.All {
			a[7] = "ip"
		}
		_, err = e.Run("tc", a...)
		if err != nil && a[0] == "filter" && a[7] == "all" {
			a[7] = "ip"
			_, err = e.Run("tc", a...)
			e.Caps.All = false
		}
		if err != nil {
			return err
		}
		if a[0] == "qdisc" {
			devs = append(devs, a[3])
			if err = atomicJSON(e.Path, devs); err != nil {
				if ok, _ := e.owned(a[3]); ok {
					_, _ = e.Run("tc", "qdisc", "del", "dev", a[3], "root")
				}
				return err
			}
		}
	}
	for _, l := range p.Leaves {
		if e.Attach(l) {
			e.Caps.FQ++
		}
	}
	for _, a := range p.Rules {
		bulk := len(a) > 3 && a[3] == "connbytes"
		if bulk && !e.Caps.Bulk {
			continue
		}
		if _, err = e.ipt(a...); err != nil {
			if bulk && a[len(a)-1] == mark(48) {
				e.Caps.Bulk = false
				err = nil
				continue
			}
			return err
		}
	}
	return nil
}
