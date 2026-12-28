package applet

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
)

var errChanged = errors.New("流控设置已变化，请重新读取后再保存")
var errStored = errors.New("配置已保存，部分规则尚未生效")

func (c Config) revision(paused bool) string {
	raw, _ := json.Marshal(c)
	return fmt.Sprintf(`"%x-%t"`, sha256.Sum256(raw), paused)
}

type limitRow struct {
	DeviceRule
	Active int    `json:"tcp_active"`
	State  string `json:"tcp_limit_state"`
}

type limitsView struct {
	Revision string     `json:"revision"`
	Mode     string     `json:"mode"`
	WAN      string     `json:"wan,omitempty"`
	Enabled  bool       `json:"enabled"`
	Active   bool       `json:"active"`
	Paused   bool       `json:"paused"`
	TCPError string     `json:"tcp_error,omitempty"`
	Devices  []limitRow `json:"devices"`
}

func (a *app) limits() limitsView {
	a.Lock()
	defer a.Unlock()
	return a.limitsLocked()
}

// Use the last applied bindings, never a historical or browser-supplied IP.
// Unlike /state this read does not run tc, even on a busy devices page.
func (a *app) limitsLocked() limitsView {
	paused := a.paused()
	v := limitsView{
		Revision: a.cfg.revision(paused), Mode: a.cfg.Mode, WAN: a.wan, Enabled: a.cfg.Enabled, Paused: paused,
		Active: a.active && !paused, TCPError: a.tcpError, Devices: []limitRow{},
	}
	for i, d := range a.cfg.Devices {
		if d.MAC == "" {
			continue
		}
		d.IP = ""
		if v.Active && i < len(a.resolved.Devices) && a.resolved.Devices[i].MAC == d.MAC {
			d.IP = a.resolved.Devices[i].IP
		}
		row := limitRow{DeviceRule: d, State: "inactive"}
		switch {
		case !v.Active || !d.Enabled:
		case d.IP == "":
			row.State = "waiting"
		case d.TCP == 0:
			row.State = "unlimited"
		case a.tcpError != "":
			row.State = "unavailable"
		default:
			row.Active, row.State = a.tcpCounts[d.IP], "watching"
			if row.Active >= d.TCP {
				row.State = "limited"
			}
		}
		v.Devices = append(v.Devices, row)
	}
	return v
}
