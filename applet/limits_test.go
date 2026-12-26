package applet

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"strings"
	"testing"
)

func TestEmergencyReleasesTCPGateEvenWithDamagedQueueRecord(t *testing.T) {
	a, f := setup(t)
	f.table = "-N ZTEPLUS_QOS_TCP\n-A FORWARD -i br0 -o ppp0 -j ZTEPLUS_QOS_TCP\n"
	if err := os.WriteFile(a.e.Path, []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := a.update(nil, true); err == nil || f.table != "" || !a.paused() {
		t.Fatalf("cleanup must release the gate and report invalid queue metadata: %q, %v", f.table, err)
	}
}

func TestDeviceLimitsReadAndConditionalSave(t *testing.T) {
	a, f := setup(t)
	c := sample()
	peer := Device{"192.168.9.8", c.Devices[0].MAC, ""}
	a.peers = func(string) []Device { return []Device{peer} }
	a.count = func(_ string, counts map[string]int) error { counts[peer.IP] = 10; return nil }
	if err := a.update(&c, false); err != nil {
		t.Fatal(err)
	}
	f.commands = nil
	h := a.handler()
	call := func(method, path string, body Config, revision string, status int) limitsView {
		t.Helper()
		raw, _ := json.Marshal(body)
		r := httptest.NewRequest(method, "http://"+a.hostAddr()+"/api/"+path, strings.NewReader(string(raw)))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("If-Match", revision)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("status %d want %d: %s", w.Code, status, w.Body.String())
		}
		var out limitsView
		if method == "GET" {
			if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
				t.Fatal(err)
			}
		}
		return out
	}
	state := call("GET", "limits", Config{}, "", 200)
	if len(f.commands) != 0 || len(state.Devices) != 1 || state.Devices[0].IP != peer.IP || state.WAN != "ppp0" {
		t.Fatalf("limits should return the applied bindings without polling tc: %+v", state)
	}
	call("POST", "limits", c, state.Revision, 404)
	c.Devices = append([]DeviceRule{}, c.Devices...)
	c.Devices[0].TCP = 10
	call("POST", "config", c, state.Revision, 200)
	view := call("GET", "limits", Config{}, "", 200)
	if view.Devices[0].State != "limited" || view.Devices[0].Active != 10 || view.Revision == state.Revision {
		t.Fatalf("bad readback: %+v", view)
	}
	if strings.Contains(strings.Join(f.commands, " "), "qdisc del") {
		t.Fatal("adjusting TCP interrupted shaping")
	}
	call("POST", "config", sample(), state.Revision, 409)
	if a.cfg.Devices[0].TCP != 10 {
		t.Fatal("stale editor overwrote newer limits")
	}
	if err := a.update(nil, true); err != nil {
		t.Fatal(err)
	}
	call("POST", "config", c, view.Revision, 409)
	if !a.paused() {
		t.Fatal("stale editor undid the emergency stop")
	}
}

func TestGateLeavesEquivalentKernelRulesInPlace(t *testing.T) {
	a, f := setup(t)
	c := sample()
	c.Devices[0].MAC = "02:00:00:00:00:ab"
	c.Devices[0].TCP = 2
	f.table = "-N ZTEPLUS_QOS_TCP\n" +
		"-A FORWARD -i br0 -o ppp0 -p tcp -m tcp --tcp-flags FIN,SYN,RST,ACK SYN -m state --state NEW -j ZTEPLUS_QOS_TCP\n" +
		"-A ZTEPLUS_QOS_TCP -s 192.168.9.2/32 -m mac --mac-source 02:00:00:00:00:ab -j DROP\n"
	for _, mac := range []string{"02:00:00:00:00:ab", "02:00:00:00:00:AB"} {
		f.table = strings.ReplaceAll(f.table, "02:00:00:00:00:ab", mac)
		f.commands = nil
		if err := a.e.syncGate(c, "ppp0", map[string]int{"192.168.9.2": 3}); err != nil {
			t.Fatal(err)
		}
		if len(f.commands) != 1 || f.commands[0] != "iptables -t mangle -S" {
			t.Fatalf("recreated an unchanged rule: %v", f.commands)
		}
	}
}

func TestSavedLimitsReportDegradedEnforcement(t *testing.T) {
	a, _ := setup(t)
	c := sample()
	a.peers = func(string) []Device { return []Device{{c.Devices[0].IP, c.Devices[0].MAC, ""}} }
	a.count = func(string, map[string]int) error { return errors.New("unreadable") }
	if err := a.update(&c, false); err != nil {
		t.Fatal(err)
	}
	c.Devices = append([]DeviceRule{}, c.Devices...)
	c.Devices[0].TCP = 128
	body, _ := json.Marshal(c)
	req := httptest.NewRequest("POST", "http://"+a.hostAddr()+"/api/config", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	a.handler().ServeHTTP(w, req)
	var view limitsView
	if w.Code != http.StatusAccepted || json.Unmarshal(w.Body.Bytes(), &view) != nil || len(view.Devices) != 1 ||
		view.Devices[0].State != "unavailable" || view.Devices[0].TCP != 128 || view.TCPError == "" || !view.Active {
		t.Fatalf("expected saved but unavailable: %d %s", w.Code, w.Body.String())
	}
}

func TestMACUplinkRequiresCurrentClient(t *testing.T) {
	var found bool
	for _, r := range BuildPlan(sample(), "ppp0", Caps{}).Rules {
		line := strings.Join(r, " ")
		if strings.Contains(line, "-s 192.168.9.2") {
			found = true
			if !strings.Contains(line, "-i br0") || !strings.Contains(line, "--mac-source 02:00:00:00:00:01") {
				t.Fatal(line)
			}
		}
	}
	if !found {
		t.Fatal("missing upload rule")
	}
}

func TestGateFollowsLoadAndDisappearsOnReadFailure(t *testing.T) {
	a, f := setup(t)
	c := sample()
	c.Mode = "tcp_only"
	c.Devices[0].TCP = 3
	const mac = "02:00:00:00:00:01"
	const ip = "192.168.9.5"
	a.peers = func(string) []Device { return []Device{{ip, mac, ""}} }
	n := 3
	a.count = func(lan string, counts map[string]int) error {
		if n < 0 {
			return errors.New("read failed")
		}
		if lan != c.LAN || len(counts) != 1 {
			t.Fatalf("bad targets: %s %v", lan, counts)
		}
		counts[ip] = n
		return nil
	}
	if err := a.update(&c, false); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(f.commands, "\n")
	for _, want := range []string{
		"iptables -t mangle -I FORWARD -i br0 -o ppp0 -p tcp -m tcp --tcp-flags FIN,SYN,RST,ACK SYN -m state --state NEW -j ZTEPLUS_QOS_TCP",
		"iptables -t mangle -A ZTEPLUS_QOS_TCP -s 192.168.9.5/32 -m mac --mac-source " + mac + " -j DROP",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %s in %s", want, got)
		}
	}
	if strings.Contains(got, "qdisc add") || strings.Contains(got, "-t filter") {
		t.Fatal(got)
	}
	n = 1
	if err := a.update(nil, false); err != nil || strings.Contains(f.table, "ZTEPLUS_QOS_TCP") {
		t.Fatalf("not released: %s %v", f.table, err)
	}
	n = 5
	if err := a.update(nil, false); err != nil || !strings.Contains(f.table, "ZTEPLUS_QOS_TCP") {
		t.Fatalf("not gated: %s %v", f.table, err)
	}
	n = -1
	_ = a.update(nil, false)
	if a.tcpError == "" || strings.Contains(f.table, "ZTEPLUS_QOS_TCP") {
		t.Fatalf("failed sample held gate: %s", f.table)
	}
}

func TestTCPCountsOnlyActiveOriginalIPv4Flows(t *testing.T) {
	const ip = "192.168.9.2"
	table := strings.Repeat("ipv4 2 udp 17 30 src=192.168.9.2 dst=203.0.113.1\n", 6000) +
		"ipv4 2 tcp 6 120 ESTABLISHED src=192.168.9.2 dst=203.0.113.2 sport=6000 dport=443 src=203.0.113.2 dst=192.168.9.2\n" +
		"ipv4 2 tcp 6 40 SYN_SENT src=192.168.9.2 dst=203.0.113.2\n" +
		"ipv4 2 tcp 6 28 TIME_WAIT src=192.168.9.2 dst=203.0.113.2\n" +
		"ipv4 2 tcp 6 120 ESTABLISHED src=192.168.9.2 dst=192.168.9.1\n" +
		"ipv4 2 tcp 6 120 ESTABLISHED src=203.0.113.2 dst=192.168.9.2 src=192.168.9.2 dst=203.0.113.2\n"
	counts := map[string]int{ip: 0}
	if err := scanTCP(strings.NewReader(table), []netip.Prefix{netip.MustParsePrefix("192.168.9.0/24")}, counts); err != nil || counts[ip] != 2 || len(counts) != 1 {
		t.Fatalf("expected two outbound connections, got %v, err=%v", counts, err)
	}
}

func TestConnectionOnlyModeDoesNotInstallQueues(t *testing.T) {
	c := sample()
	c.Mode = "tcp_only"
	c.Devices[0].TCP = 256
	if err := c.validate(); err != nil {
		t.Fatal(err)
	}
	if plan := BuildPlan(c, "ppp0", Caps{}); len(plan.TC) != 0 || len(plan.Rules) != 0 {
		t.Fatal("connection-only mode touched bandwidth shaping")
	}
	for _, n := range []int{-1, 65536} {
		c.Devices[0].TCP = n
		if c.validate() == nil {
			t.Fatalf("accepted %d", n)
		}
	}
	c.Devices[0].TCP = 1
	c.Devices[0].MAC = ""
	if c.validate() == nil {
		t.Fatal("TCP gate must have a MAC")
	}
}

func TestMACRuleWaitsForUniqueLANOwner(t *testing.T) {
	c := sample()
	mac := c.Devices[0].MAC
	for _, peers := range [][]Device{
		nil,
		{{"192.168.9.2", "02:00:00:00:00:02", "other"}},
		{{"192.168.9.2", mac, ""}, {"192.168.9.3", mac, ""}},
		{{"192.168.9.2", mac, ""}, {"192.168.9.2", "02:00:00:00:00:02", ""}},
	} {
		resolved := resolve(c, peers)
		if resolved.Devices[0].IP != "" {
			t.Fatalf("stale or ambiguous address retained: %+v", peers)
		}
		if got := BuildPlan(resolved, "ppp0", Caps{}); len(got.Leaves) != 7 {
			t.Fatal("offline MAC should not install a bandwidth class")
		}
	}
	resolved := resolve(c, []Device{{"192.168.9.3", strings.ToUpper(mac), ""}})
	if resolved.Devices[0].IP != "192.168.9.3" || c.Devices[0].IP != "192.168.9.2" {
		t.Fatal("lease change must not mutate persisted config")
	}
	c.Devices[0].MAC = ""
	if resolve(c, nil).Devices[0].IP != "192.168.9.2" {
		t.Fatal("legacy IP-only rule changed")
	}
}
