package applet

import (
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

type Config struct {
	Enabled bool         `json:"enabled"`
	Mode    string       `json:"mode"`
	WAN     string       `json:"wan_iface"`
	LAN     string       `json:"lan_iface"`
	Up      int          `json:"upload_mbps"`
	Down    int          `json:"download_mbps"`
	Reserve int          `json:"headroom_pct"`
	ACK     bool         `json:"ack_priority"`
	DSCP    bool         `json:"dscp_priority"`
	Bulk    bool         `json:"bulk_demote"`
	Devices []DeviceRule `json:"devices"`
}
type DeviceRule struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	IP       string `json:"ip"`
	MAC      string `json:"mac"`
	Priority string `json:"priority"`
	Up       int    `json:"up_limit_mbps"`
	Down     int    `json:"down_limit_mbps"`
	Enabled  bool   `json:"enabled"`
	TCP      int    `json:"tcp_limit,omitempty"`
}

func defaultLANBridge() string {
	if v := strings.TrimSpace(os.Getenv("RPKG_LAN_BRIDGE")); v != "" && iface.MatchString(v) && v != "lo" {
		return v
	}
	return "br0"
}

func defaults() Config {
	return Config{false, "upload_only", "", defaultLANBridge(), 50, 500, 10, true, true, true, []DeviceRule{}}
}

var iface = regexp.MustCompile("^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,14}$")
var idRE = regexp.MustCompile("^[a-zA-Z0-9_-]{1,64}$")

func private(s string) bool { a, e := netip.ParseAddr(s); return e == nil && a.Is4() && a.IsPrivate() }
func validMAC(s string) bool {
	m, e := net.ParseMAC(s)
	return e == nil && len(m) == 6 && m[0]&1 == 0 && m.String() != "00:00:00:00:00:00" && strings.EqualFold(s, m.String())
}
func wanOK(s string) bool {
	lanBr := defaultLANBridge()
	return iface.MatchString(s) && s != "br0" && s != "br-lan" && s != lanBr && s != "lo" && !strings.HasPrefix(s, "tun") && !strings.HasPrefix(s, "wg") && !strings.HasPrefix(s, "ifb")
}
func (c Config) validate() error {
	if (c.Mode != "upload_only" && c.Mode != "both" && c.Mode != "tcp_only") || !iface.MatchString(c.LAN) || c.LAN == "lo" || c.WAN == c.LAN || c.WAN != "" && !wanOK(c.WAN) || c.Up < 1 || c.Up > 2500 || c.Down < 1 || c.Down > 2500 || c.Reserve < 0 || c.Reserve > 30 || len(c.Devices) > 32 {
		return errors.New("请检查模式、接口、带宽、余量和设备数量")
	}
	seen := map[string]bool{}
	for _, d := range c.Devices {
		if d.TCP < 0 || d.TCP > 65535 || (d.TCP > 0 && d.MAC == "") {
			return errors.New("TCP 并发上限需为 0–65535 的整数，启用时须填写 MAC")
		}
		if !idRE.MatchString(d.ID) || len(d.Name) > 96 || strings.IndexFunc(d.Name, unicode.IsControl) >= 0 ||
			(d.IP != "" || d.MAC == "") && !private(d.IP) || d.MAC != "" && !validMAC(d.MAC) ||
			d.Up < 0 || d.Up > 2500 || d.Down < 0 || d.Down > 2500 ||
			d.Priority != "high" && d.Priority != "normal" && d.Priority != "low" {
			return errors.New("设备规则无效，请检查私网 IPv4、MAC、优先级及限速")
		}
		for _, s := range []string{"id" + d.ID, "ip" + d.IP, "mac" + strings.ToLower(d.MAC)} {
			if s == "mac" || s == "ip" {
				continue
			}
			if seen[s] {
				return errors.New("设备重复")
			}
			seen[s] = true
		}
	}
	return nil
}
func atomicJSON(path string, v any) error {
	f, e := os.CreateTemp(filepath.Dir(path), ".qos-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	e = json.NewEncoder(f).Encode(v)
	ce := f.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	return os.Rename(f.Name(), path)
}
func load(path string) (Config, error) {
	c := defaults()
	b, e := os.ReadFile(path)
	if os.IsNotExist(e) {
		return c, nil
	}
	if e != nil {
		return c, e
	}
	if e = json.Unmarshal(b, &c); e != nil {
		return defaults(), e
	}
	return c, c.validate()
}
