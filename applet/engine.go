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
		args := strings.Join(a, " ")
		if len(args) > 96 {
			args = args[:96] + "..."
		}
		return string(b), fmt.Errorf("%s %s: %w %.180s", name, args, e, strings.TrimSpace(string(b)))
	}
	return string(b), nil
}

func hasMatch(args []string, mod string) bool {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "-m" && args[i+1] == mod {
			return true
		}
	}
	return false
}

func isMissingMatchErr(err error) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "no chain/target/match") ||
		strings.Contains(s, "couldn't load match") ||
		strings.Contains(s, "unknown option") ||
		strings.Contains(s, "unsupported")
}

func (e *Engine) degradeOptionalMatch(args []string, err error) bool {
	if !isMissingMatchErr(err) {
		return false
	}
	// Check more specific optional kernel matches before multiport so a rule
	// combining "-m multiport ... -m length ..." degrades length first.
	switch {
	case e.Caps.Bulk && hasMatch(args, "connbytes"):
		e.Caps.Bulk = false
		return true
	case !e.Caps.NoDSCP && hasMatch(args, "dscp"):
		e.Caps.NoDSCP = true
		return true
	case !e.Caps.NoLength && hasMatch(args, "length"):
		e.Caps.NoLength = true
		return true
	case !e.Caps.NoMAC && hasMatch(args, "mac"):
		e.Caps.NoMAC = true
		return true
	case !e.Caps.NoMultiport && hasMatch(args, "multiport"):
		e.Caps.NoMultiport = true
		return true
	default:
		return false
	}
}

func (e *Engine) flushShapingChains() error {
	out, err := e.ipt("-S")
	if err != nil {
		return err
	}
	var errs []error
	for _, suffix := range []string{"UP", "DN", "LOCAL"} {
		errs = append(errs, e.removeChain(out, prefix+suffix))
	}
	return errors.Join(errs...)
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
	for attempt := 0; attempt < 6; attempt++ {
		if attempt > 0 {
			if ferr := e.flushShapingChains(); ferr != nil {
				return ferr
			}
			p = BuildPlan(c, wan, e.Caps)
		}
		degraded := false
		for _, a := range p.Rules {
			if _, err = e.ipt(a...); err != nil {
				if e.degradeOptionalMatch(a, err) {
					err = nil
					degraded = true
					break
				}
				return err
			}
		}
		if !degraded {
			return nil
		}
	}
	return errors.New("iptables 规则降级重试次数超限")
}
