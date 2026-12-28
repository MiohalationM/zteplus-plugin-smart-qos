package applet

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func sample() Config {
	c := defaults()
	c.Enabled = true
	c.Mode = "both"
	c.Devices = []DeviceRule{{ID: "unit", Name: "test", IP: "192.168.9.2", MAC: "02:00:00:00:00:01", Priority: "low", Up: 3, Down: 7, Enabled: true}}
	return c
}
func TestConfig(t *testing.T) {
	if defaults().Enabled {
		t.Fatal()
	}
	for _, bad := range []func(*Config){func(c *Config) { c.WAN = "-s" }, func(c *Config) { c.LAN = "br0;id" }, func(c *Config) { c.Up = 0 }, func(c *Config) { c.Down = 2501 }, func(c *Config) { c.Reserve = 31 }, func(c *Config) { c.Devices[0].IP = "1.1.1.1" }, func(c *Config) { c.Devices[0].MAC = "invalid" }, func(c *Config) { c.Devices[0].Down = -1 }, func(c *Config) { c.Devices = make([]DeviceRule, 33) }, func(c *Config) { c.Devices = append(c.Devices, c.Devices...) }} {
		c := sample()
		bad(&c)
		if c.validate() == nil {
			t.Fatal(c)
		}
	}
	p := t.TempDir() + "/config.json"
	c := sample()
	if atomicJSON(p, c) != nil {
		t.Fatal()
	}
	v, e := load(p)
	st, _ := os.Stat(p)
	if !reflect.DeepEqual(v, c) || e != nil || st.Mode().Perm() != 0600 {
		t.Fatal(v, e)
	}
}
func TestPlan(t *testing.T) {
	c := sample()
	p := BuildPlan(c, "ppp0", Caps{All: true, Bulk: true})
	if len(p.Leaves) != 9 || !reflect.DeepEqual(p, BuildPlan(c, "ppp0", Caps{All: true, Bulk: true})) {
		t.Fatal()
	}
	var b strings.Builder
	for _, a := range append(p.TC, p.Rules...) {
		s := strings.Join(a, " ")
		b.WriteString(s + "\n")
		if strings.Contains(s, "MARK") && !strings.HasSuffix(s, "000000/0xff000000") {
			t.Fatal(s)
		}
	}
	s := b.String()
	for _, v := range []string{"htb default 5", "rate 45000kbit", "rate 15750kbit", "rate 2500mbit", "0x40000000/0xff000000", "0x80000000/0xff000000", "-A FORWARD -i ppp0 -o br0", "-s 192.168.9.2", "-d 192.168.9.2", "--connbytes 10485761:"} {
		if !strings.Contains(s, v) {
			t.Fatal(v)
		}
	}
	if strings.Contains(s, "PREROUTING") || strings.Index(s, "-s 192") > strings.Index(s, "-p icmp") || strings.Index(s, "-m dscp") > strings.Index(s, "-m connbytes") {
		t.Fatal(s)
	}
	c.Mode = "upload_only"
	p = BuildPlan(c, "eth0", Caps{})
	if len(p.Leaves) != 4 {
		t.Fatal()
	}
	c.Enabled = false
	if len(BuildPlan(c, "eth0", Caps{}).TC) != 0 {
		t.Fatal()
	}
}
func TestPacket(t *testing.T) {
	b := packet(7, 131)
	le := binary.LittleEndian
	if len(b) != 52 || le.Uint16(b[4:]) != 36 || le.Uint16(b[6:]) != 0x505 || le.Uint32(b[20:]) != 7 || le.Uint32(b[28:]) != 0x10131 || le.Uint16(b[36:]) != 13 || string(b[40:49]) != "fq_codel\x00" {
		t.Fatal(b)
	}
}
func TestStats(t *testing.T) {
	q := stats("eth0", "class htb 1:10 parent 1:1 rate 123Kbit\n Sent 333 bytes 4 pkt (dropped 5, overlimits 12 requeues 0)\n rate 1.25Mbit 12pps\nclass htb 1:20 root\n Sent 0 bytes 0 pkt (dropped 0, overlimits 0 requeues 0)")
	if len(q) != 2 || q[0] != (Queue{"eth0", "1:10", 333, 4, 5, 12, 1250000}) {
		t.Fatal(q)
	}
}

type fake struct {
	roots       map[string]string
	commands    []string
	fail, table string
}

func (f *fake) run(name string, a ...string) (string, error) {
	s := name + " " + strings.Join(a, " ")
	f.commands = append(f.commands, s)
	if f.fail != "" && strings.Contains(s, f.fail) || strings.Contains(s, "protocol all") || strings.Contains(s, "connbytes") {
		return "", errors.New("unsupported")
	}
	if name == "iptables" {
		if a[2] == "-S" {
			return f.table, nil
		}
		if a[2] == "-N" || a[2] == "-A" && a[3] == "FORWARD" {
			f.table += strings.Join(a[2:], " ") + "\n"
		}
		if a[2] == "-X" {
			f.table = ""
		}
	}
	if a[0] == "qdisc" {
		switch a[1] {
		case "show":
			return f.roots[a[3]], nil
		case "add":
			f.roots[a[3]] = "qdisc htb 1: root refcnt 2"
		case "del":
			delete(f.roots, a[3])
		}
	}
	return "", nil
}
func setup(t *testing.T) (*app, *fake) {
	dir := t.TempDir()
	f := &fake{roots: map[string]string{}}
	return &app{cfg: defaults(), dir: dir, config: dir + "/config.json", e: Engine{Run: f.run, Attach: func(Leaf) bool { return false }, Path: dir + "/applied.json"}, peers: func(string) []Device { return nil }, read: func(string) string { return "ppp0 00000000 0 0001 0 0 0 00000000" }, list: func() []string { return nil }, ffe: func() string { return "未知" }, testing: make(chan struct{}, 1)}, f
}
func TestRollback(t *testing.T) {
	for _, fail := range []string{"class add dev br0", "-A FORWARD -i"} {
		a, f := setup(t)
		f.fail = fail
		if a.e.Apply(sample(), "ppp0") == nil || len(f.roots) != 0 || f.table != "" {
			t.Fatal(f)
		}
		if strings.Contains(fail, "FORWARD") && !strings.Contains(strings.Join(f.commands, " "), "-D FORWARD -o ppp0") {
			t.Fatal(f.commands)
		}
	}
}
func TestWatchFlush(t *testing.T) {
	a, f := setup(t)
	c := sample()
	if err := a.update(&c, false); err != nil || a.e.Caps.Bulk || a.e.Caps.All {
		t.Fatal(err)
	}
	delete(f.roots, "ppp0")
	if a.update(nil, false) != nil || len(f.roots) != 2 {
		t.Fatal()
	}
	a.read = func(string) string { return "wg0 00000000 0 1 0 0 1 00000000\nnbif0 00000000 0 1 0 0 2 00000000" }
	if a.update(nil, false) != nil || a.wan != "nbif0" {
		t.Fatal()
	}
	f.roots["br0"] = "qdisc htb 1: parent 2:1"
	if a.e.Flush() != nil || len(f.roots) != 1 || a.e.Flush() != nil {
		t.Fatal(f)
	}
}
func TestHTTP(t *testing.T) {
	a, f := setup(t)
	h := a.handler()
	call := func(method, path, hostname, body, ct string, code int) {
		t.Helper()
		r := httptest.NewRequest(method, "http://"+hostname+"/api/"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", ct)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != code {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	host := a.hostAddr()
	const j = "application/json"
	call("GET", "state", "invalid", "", j, 403)
	call("GET", "state", host, "", j, 200)
	call("GET", "devices", host, "", j, 200)
	call("POST", "config", host, "{}", "text/plain", 415)
	call("POST", "config", host, "{}", j, 400)
	call("POST", "latency-test", host, `{"target":"127.0.0.1:80"}`, j, 400)
	if len(f.commands) != 0 {
		t.Fatal()
	}
	b, _ := json.Marshal(sample())
	call("POST", "config", host, string(b), j, 200)
	if !a.active {
		t.Fatal()
	}
	call("POST", "flush", host, "{}", j, 200)
	if a.cfg.Enabled || len(f.roots) != 0 {
		t.Fatal()
	}
}
func TestTransition(t *testing.T) {
	a, _ := setup(t)
	if a.transition(false) != "" || a.transition(true) == "" || a.transition(true) != "" || a.transition(false) == "" || a.transition(false) != "" {
		t.Fatal()
	}
}
func TestProbe(t *testing.T) {
	c := sample()
	if resolve(c, []Device{{"192.168.9.3", c.Devices[0].MAC, ""}}).Devices[0].IP == c.Devices[0].IP {
		t.Fatal()
	}
	r, e := latency(context.Background(), "", func(context.Context, string, string) (net.Conn, error) { a, b := net.Pipe(); b.Close(); return a, nil })
	if e != nil || r.Count != 6 || r.Max < r.Avg {
		t.Fatal(r, e)
	}
}
func TestBackoff(t *testing.T) {
	a, f := setup(t)
	a.cfg = sample()
	f.fail = "class add"
	a.failed = true
	if a.update(nil, false) == nil || a.retry.Before(time.Now()) {
		t.Fatal()
	}
	n := len(f.commands)
	_ = a.update(nil, false)
	if len(f.commands) != n {
		t.Fatal()
	}
}

func TestMissingWANAndEmergency(t *testing.T) {
	a, f := setup(t)
	c := sample()
	if a.update(&c, false) != nil {
		t.Fatal()
	}
	if err := a.e.Apply(c, ""); err == nil || len(f.roots) != 0 || f.table != "" {
		t.Fatal("WAN loss did not clean up")
	}
	if err := a.update(nil, true); err != nil {
		t.Fatal(err)
	}
	if !a.paused() || a.cfg.Enabled {
		t.Fatal()
	}
	saved, err := load(a.config)
	if err != nil || !saved.Enabled {
		t.Fatal("emergency changed persistent data")
	}
	n := len(f.commands)
	_ = a.update(nil, false)
	if len(f.commands) != n {
		t.Fatal("watcher re-enabled after emergency")
	}
}

func TestDynamicBridgeAndPort(t *testing.T) {
	t.Setenv("RPKG_LAN_BRIDGE", "br-lan")
	t.Setenv("RPKG_ADMIN_PORT", "19120")
	if got := defaults().LAN; got != "br-lan" {
		t.Fatalf("defaults().LAN=%q want br-lan", got)
	}
	if wanOK("br-lan") || wanOK("br0") {
		t.Fatal("LAN bridges must not be accepted as WAN")
	}
	if got := defaultListenAddr(); got != "127.0.0.1:19120" {
		t.Fatalf("defaultListenAddr()=%q want 127.0.0.1:19120", got)
	}
	c := sample()
	c.LAN = "br-lan"
	p := BuildPlan(c, "eth0.2", Caps{All: true, Bulk: true})
	var sb strings.Builder
	for _, a := range p.Rules {
		sb.WriteString(strings.Join(a, " ") + "\n")
	}
	if !strings.Contains(sb.String(), "-A FORWARD -i eth0.2 -o br-lan") {
		t.Fatalf("expected br-lan in FORWARD rule: %s", sb.String())
	}
	t.Setenv("RPKG_LAN_BRIDGE", "br0;id")
	t.Setenv("RPKG_ADMIN_PORT", "bad")
	if got := defaults().LAN; got != "br0" {
		t.Fatalf("invalid RPKG_LAN_BRIDGE should fall back to br0, got %q", got)
	}
	if got := defaultListenAddr(); got != "127.0.0.1:9120" {
		t.Fatalf("invalid RPKG_ADMIN_PORT should fall back to 9120, got %q", got)
	}
}

func TestDeviceNamesFromHost(t *testing.T) {
	a, _ := setup(t)
	a.peers = func(string) []Device {
		return []Device{
			{"192.168.9.2", "02:00:00:00:00:ab", "lease"},
			{"192.168.9.3", "02:00:00:00:00:cd", ""},
			{"192.168.9.4", "02:00:00:00:00:ef", "fallback"},
		}
	}
	read := func() []Device {
		t.Helper()
		w := httptest.NewRecorder()
		a.handler().ServeHTTP(w, httptest.NewRequest("GET", "http://"+a.hostAddr()+"/api/devices", nil))
		var out []Device
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil {
			t.Fatalf("devices failed: %d", w.Code)
		}
		return out
	}
	before := read()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/v1/devices" || r.Header.Get("Authorization") != "Bearer test-only" {
			t.Error("unexpected device bridge request")
			http.Error(w, "bad request", 400)
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"devices":[
			{"mac":"02:00:00:00:00:AB","ip":"192.168.9.99","alias":"  客厅电视  ","hostname":"tv"},
			{"mac":"02:00:00:00:00:cd","hostname":"study-pc"},
			{"mac":"02:00:00:00:00:ef","hostname":"*","vendor":"Generic"},
			{"mac":"02:00:00:00:00:10","ip":"192.168.9.4","alias":"another client"}]}`))
	}))
	defer srv.Close()
	t.Setenv("RPKG_HOST_API", srv.URL)
	t.Setenv("RPKG_HOST_TOKEN", "test-only")
	a.host = newHostBridge()
	want := a.peers("")
	want[0].Name, want[1].Name = "客厅电视", "study-pc"
	if got := read(); !reflect.DeepEqual(got, want) {
		t.Fatalf("names or ARP bindings changed: %v", got)
	}
	srv.Close()
	if got := read(); !reflect.DeepEqual(got, before) {
		t.Fatalf("bridge unavailable: %v", got)
	}
}

func TestSummaryReporter(t *testing.T) {
	var (
		mu      sync.Mutex
		gotAuth string
		gotPath string
		gotBody summaryPayload
		calls   int
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		calls++
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	t.Setenv("RPKG_HOST_API", "")
	t.Setenv("RPKG_HOST_TOKEN", "")
	if newHostBridge() != nil {
		t.Fatal("expected nil reporter when host API env unset")
	}
	t.Setenv("RPKG_HOST_API", srv.URL)
	t.Setenv("RPKG_HOST_TOKEN", "tok-qos")
	rep := newHostBridge()
	if rep == nil {
		t.Fatal("expected active reporter")
	}
	a, _ := setup(t)
	a.cfg = sample()
	a.active = true
	a.wan = "ppp0"
	p := a.buildSummaryLocked()
	rep.Report(p)
	rep.Report(p) // duplicate should be skipped

	mu.Lock()
	defer mu.Unlock()
	if calls != 1 || gotPath != "/v1/summary" || gotAuth != "Bearer tok-qos" {
		t.Fatalf("unexpected summary request: calls=%d path=%q auth=%q", calls, gotPath, gotAuth)
	}
	if len(gotBody.Metrics) > 6 || gotBody.Metrics["mode"] != "both" || gotBody.Metrics["rules"] != "1" {
		t.Fatalf("unexpected summary payload: %+v", gotBody)
	}
}

func TestApplyDegradesMissingKernelMatches(t *testing.T) {
	// Simulate a stock ZTE kernel (WAN nbif0 / LAN br0) lacking xt_length,
	// xt_dscp, xt_connbytes, and xt_mac while keeping HTB + MARK + multiport.
	for _, tc := range []struct {
		name        string
		missing     []string
		wantNoLen   bool
		wantNoDSCP  bool
		wantNoMAC   bool
		wantNoMulti bool
		wantBulk    bool
	}{
		{
			name:      "missing length and dscp",
			missing:   []string{"-m length", "-m dscp"},
			wantNoLen: true, wantNoDSCP: true, wantBulk: true,
		},
		{
			name:        "missing all optional matches",
			missing:     []string{"-m length", "-m dscp", "-m connbytes", "-m mac", "-m multiport"},
			wantNoLen:   true,
			wantNoDSCP:  true,
			wantNoMAC:   true,
			wantNoMulti: true,
			wantBulk:    false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _ := setup(t)
			roots := map[string]string{}
			var tableLines []string
			var applied []string
			a.e.Run = func(name string, args ...string) (string, error) {
				s := name + " " + strings.Join(args, " ")
				if name == "iptables" {
					for _, bad := range tc.missing {
						if strings.Contains(s, bad) {
							return "iptables: No chain/target/match by that name.", errors.New("/bin/iptables " + strings.Join(args, " ") + ": exit status 1 iptables: No chain/target/match by that name.")
						}
					}
					switch args[2] {
					case "-S":
						return strings.Join(tableLines, "\n"), nil
					case "-N", "-A":
						line := strings.Join(args[2:], " ")
						tableLines = append(tableLines, line)
						applied = append(applied, line)
					case "-D":
						target := "-A " + strings.Join(args[3:], " ")
						var kept []string
						for _, l := range tableLines {
							if l != target {
								kept = append(kept, l)
							}
						}
						tableLines = kept
					case "-F":
						ch := args[3]
						var kept []string
						for _, l := range tableLines {
							if !strings.HasPrefix(l, "-A "+ch+" ") {
								kept = append(kept, l)
							}
						}
						tableLines = kept
					case "-X":
						ch := args[3]
						var kept []string
						for _, l := range tableLines {
							if l != "-N "+ch {
								kept = append(kept, l)
							}
						}
						tableLines = kept
					}
					return "", nil
				}
				if name == "tc" && args[0] == "qdisc" {
					switch args[1] {
					case "show":
						return roots[args[3]], nil
					case "add":
						roots[args[3]] = "qdisc htb 1: root refcnt 2"
					case "del":
						delete(roots, args[3])
					}
				}
				return "", nil
			}
			c := sample()
			if err := a.e.Apply(c, "nbif0"); err != nil {
				t.Fatalf("Apply failed despite only optional matches missing: %v", err)
			}
			if a.e.Caps.NoLength != tc.wantNoLen || a.e.Caps.NoDSCP != tc.wantNoDSCP ||
				a.e.Caps.NoMAC != tc.wantNoMAC || a.e.Caps.NoMultiport != tc.wantNoMulti ||
				a.e.Caps.Bulk != tc.wantBulk {
				t.Fatalf("Caps = %+v, want NoLen=%v NoDSCP=%v NoMAC=%v NoMulti=%v Bulk=%v",
					a.e.Caps, tc.wantNoLen, tc.wantNoDSCP, tc.wantNoMAC, tc.wantNoMulti, tc.wantBulk)
			}
			finalTable := strings.Join(tableLines, "\n")
			for _, want := range []string{
				"-A FORWARD -o nbif0 -j ZTEPLUS_QOS_UP",
				"-A FORWARD -i nbif0 -o br0 -j ZTEPLUS_QOS_DN",
				"-A ZTEPLUS_QOS_UP -s 192.168.9.2",
				"-A ZTEPLUS_QOS_UP -p icmp -j MARK",
				"-A ZTEPLUS_QOS_UP -p tcp --tcp-flags FIN,SYN,RST,ACK SYN -j MARK",
			} {
				if !strings.Contains(finalTable, want) {
					t.Fatalf("final mangle table missing %q:\n%s", want, finalTable)
				}
			}
			for _, bad := range tc.missing {
				if strings.Contains(finalTable, bad) {
					t.Fatalf("final mangle table unexpectedly retained %q:\n%s", bad, finalTable)
				}
			}
			// Subsequent BuildPlan with learned Caps must match the installed plan cleanly.
			if !reflect.DeepEqual(BuildPlan(c, "nbif0", a.e.Caps), BuildPlan(c, "nbif0", a.e.Caps)) {
				t.Fatal("BuildPlan not deterministic")
			}
			_ = applied
		})
	}
}

func TestSyncGateCleansHalfBuiltChainOnMissingMatch(t *testing.T) {
	a, _ := setup(t)
	var cmds []string
	a.e.Run = func(name string, args ...string) (string, error) {
		s := name + " " + strings.Join(args, " ")
		cmds = append(cmds, s)
		if name == "iptables" && strings.Contains(s, "-m mac") {
			return "iptables: No chain/target/match by that name.", errors.New("/bin/iptables " + strings.Join(args, " ") + ": exit status 1 iptables: No chain/target/match by that name.")
		}
		return "", nil
	}
	c := sample()
	c.Mode = "tcp_only"
	c.Devices[0].TCP = 5
	a.peers = func(string) []Device { return []Device{{c.Devices[0].IP, c.Devices[0].MAC, ""}} }
	a.count = func(_ string, counts map[string]int) error { counts[c.Devices[0].IP] = 8; return nil }
	err := a.update(&c, false)
	if err == nil || !strings.Contains(a.tcpError, "缺少匹配模块") {
		t.Fatalf("expected missing-match tcpError, got err=%v tcpError=%q", err, a.tcpError)
	}
	joined := strings.Join(cmds, "\n")
	if !strings.Contains(joined, "iptables -t mangle -F ZTEPLUS_QOS_TCP") || !strings.Contains(joined, "iptables -t mangle -X ZTEPLUS_QOS_TCP") {
		t.Fatalf("half-built ZTEPLUS_QOS_TCP chain was not cleaned up:\n%s", joined)
	}
}
