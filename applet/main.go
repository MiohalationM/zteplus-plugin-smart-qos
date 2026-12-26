package applet

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

func defaultAdminPort() string {
	v := strings.TrimSpace(os.Getenv("RPKG_ADMIN_PORT"))
	if p, err := strconv.Atoi(v); err == nil && p >= 1 && p <= 65535 {
		return strconv.Itoa(p)
	}
	return "9120"
}

func defaultListenAddr() string {
	return "127.0.0.1:" + defaultAdminPort()
}

//go:embed web/*
var web embed.FS

type app struct {
	sync.Mutex
	e                         Engine
	cfg                       Config
	config, dir, wan, problem string
	listenHost                string
	host                      *hostBridge
	active, failed            bool
	retry                     time.Time
	delay                     time.Duration
	resolved                  Config
	read                      func(string) string
	peers                     func(string) []Device
	count                     func(string, map[string]int) error
	tcpCounts                 map[string]int
	tcpError                  string
	list                      func() []string
	ffe                       func() string
	testing                   chan struct{}
}

func (a *app) hostAddr() string {
	if a.listenHost != "" {
		return a.listenHost
	}
	return defaultListenAddr()
}

func (a *app) buildSummaryLocked() summaryPayload {
	paused := a.paused()
	active := a.active && !paused
	enabled := a.cfg.Enabled && !paused
	rules := 0
	for _, d := range a.cfg.Devices {
		if d.Enabled {
			rules++
		}
	}
	modeLabel := "仅上行"
	if a.cfg.Mode == "both" {
		modeLabel = "双向"
	} else if a.cfg.Mode == "tcp_only" {
		modeLabel = "仅连接数"
	}
	stateCode := "disabled"
	stateLabel := "未启用"
	switch {
	case paused:
		stateCode = "paused"
		stateLabel = "已暂停"
	case active && a.tcpError != "":
		stateCode = "error"
		stateLabel = "并发限制待核对"
	case active:
		stateCode = "active"
		stateLabel = "运行中"
	case enabled && a.problem != "":
		stateCode = "error"
		stateLabel = "待重试"
	case enabled:
		stateCode = "pending"
		stateLabel = "待应用"
	}
	metrics := map[string]string{
		"state":     stateCode,
		"mode":      a.cfg.Mode,
		"up_mbps":   strconv.Itoa(a.cfg.Up),
		"down_mbps": strconv.Itoa(a.cfg.Down),
		"rules":     strconv.Itoa(rules),
	}
	wan := a.wan
	if wan == "" {
		wan = a.detect()
	}
	if wan != "" {
		metrics["wan"] = wan
	} else if a.cfg.LAN != "" {
		metrics["lan"] = a.cfg.LAN
	}
	var text string
	if a.cfg.Mode == "tcp_only" {
		text = fmt.Sprintf("智能流控 %s（仅连接数，规则 %d 条）", stateLabel, rules)
	} else if enabled || active {
		text = fmt.Sprintf("智能流控 %s（%s，上行 %d / 下行 %d Mbps，规则 %d 条）", stateLabel, modeLabel, a.cfg.Up, a.cfg.Down, rules)
	} else {
		text = fmt.Sprintf("智能流控 %s（%s，规则 %d 条）", stateLabel, modeLabel, rules)
	}
	return summaryPayload{Text: text, Metrics: metrics}
}

func (a *app) locked(fn func() error) error {
	f, err := os.OpenFile(a.dir+"/lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	return fn()
}
func (a *app) detect() string {
	if a.cfg.WAN != "" {
		return a.cfg.WAN
	}
	return route(a.read("/proc/net/route"), a.cfg.LAN)
}
func (a *app) paused() bool { _, e := os.Stat(a.dir + "/paused"); return e == nil }
func (a *app) transition(bad bool) string {
	if bad == a.failed {
		return ""
	}
	a.failed = bad
	if bad {
		return "流控应用失败，请检查接口与规则"
	}
	return "流控已恢复"
}
func notify(msg string) {
	u, t := os.Getenv("RPKG_NOTIFY_URL"), os.Getenv("RPKG_NOTIFY_TOKEN")
	if u == "" || t == "" || msg == "" {
		return
	}
	level := "warn"
	if msg == "流控已恢复" {
		level = "info"
	}
	b, _ := json.Marshal(map[string]string{"title": "智能流控", "message": msg, "level": level, "key": "smart-qos-" + level})
	req, e := http.NewRequest("POST", u, bytes.NewReader(b))
	if e != nil || req.URL.Hostname() != "127.0.0.1" || req.URL.Scheme != "http" {
		return
	}
	req.Header.Set("Authorization", "Bearer "+t)
	req.Header.Set("Content-Type", "application/json")
	client := http.Client{Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}, Timeout: 6 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if res, e := client.Do(req); e == nil {
		res.Body.Close()
	}
}
func (a *app) update(next *Config, emergency bool) error {
	return a.change(next, emergency, "")
}

func (a *app) change(next *Config, emergency bool, revision string) error {
	a.Lock()
	var msg string
	var sum *summaryPayload
	defer func() {
		a.Unlock()
		if msg != "" {
			go notify(msg)
		}
		if sum != nil && a.host != nil {
			go a.host.Report(*sum)
		}
	}()
	stored := false
	err := a.locked(func() error {
		defer func() {
			if a.host != nil {
				p := a.buildSummaryLocked()
				sum = &p
			}
		}()
		if emergency {
			a.tcpCounts, a.tcpError = nil, ""
			a.cfg.Enabled = false
			a.active = false
			a.failed = false
			a.problem = ""
			err := errors.Join(atomicJSON(a.dir+"/paused", true), a.e.Flush())
			if err != nil {
				a.problem = err.Error()
			}
			return err
		}
		if revision != "" && revision != a.cfg.revision(a.paused()) {
			return errChanged
		}
		if next != nil {
			if err := next.validate(); err != nil {
				return err
			}
			if err := atomicJSON(a.config, next); err != nil {
				return err
			}
			stored = true
			a.cfg = *next
			a.delay = 0
			if err := os.Remove(a.dir + "/paused"); err != nil && !os.IsNotExist(err) {
				return err
			}
		} else if a.paused() {
			a.active = false
			return nil
		}
		if !a.cfg.Enabled {
			a.tcpCounts, a.tcpError = nil, ""
			if next == nil && !a.failed {
				return nil
			}
			a.active = false
			a.problem = ""
			a.failed = false
			err := a.e.Flush()
			if err != nil {
				a.problem = err.Error()
				a.failed = true
			}
			return err
		}
		if next == nil && time.Now().Before(a.retry) {
			return nil
		}
		wan := a.detect()
		c := resolve(a.cfg, a.peers(a.cfg.LAN))
		// Updating a TCP ceiling must not tear down unaffected HTB queues.
		unchanged := next == nil && sameIPs(c, a.resolved)
		if next != nil && a.active && wan == a.wan {
			unchanged = reflect.DeepEqual(BuildPlan(c, wan, a.e.Caps), BuildPlan(a.resolved, wan, a.e.Caps))
		}
		if a.active && wan == a.wan && unchanged {
			a.resolved = c
			if c.Mode == "tcp_only" {
				return a.syncTCP(c, wan)
			}
			ok, _ := a.e.owned(wan)
			if ok && c.Mode == "both" {
				ok, _ = a.e.owned(c.LAN)
			}
			if ok {
				return a.syncTCP(c, wan)
			}
		}
		a.wan = wan
		a.resolved = c
		a.tcpCounts, a.tcpError = nil, ""
		err := a.e.Apply(c, wan)
		a.active = err == nil
		msg = a.transition(err != nil)
		if err != nil {
			a.delay = min(5*time.Minute, max(15*time.Second, a.delay*2))
			a.retry = time.Now().Add(a.delay)
			a.problem = err.Error()
		} else {
			a.delay = 0
			a.retry = time.Time{}
			a.problem = ""
			return a.syncTCP(c, wan)
		}
		return err
	})
	if stored && err != nil {
		return errors.Join(errStored, err)
	}
	return err
}
func sameIPs(c, d Config) bool {
	if len(c.Devices) != len(d.Devices) {
		return false
	}
	for i, v := range c.Devices {
		if v.IP != d.Devices[i].IP {
			return false
		}
	}
	return true
}
func (a *app) state() any {
	a.Lock()
	defer a.Unlock()
	qs := []Queue{}
	paused := a.paused()
	cfg := a.cfg
	if paused {
		cfg.Enabled = false
	}
	active := a.active && !paused
	if active && cfg.Mode != "tcp_only" {
		for _, dev := range []string{a.wan, a.cfg.LAN} {
			if s, e := a.e.Run("tc", "-s", "class", "show", "dev", dev); e == nil {
				qs = append(qs, stats(dev, s)...)
			}
			if a.cfg.Mode != "both" {
				break
			}
		}
	}
	return map[string]any{"config": cfg, "limits": a.limitsLocked(), "active": active, "paused": paused, "error": a.problem, "wan": a.detect(), "lan": a.cfg.LAN, "interfaces": a.list(), "ffe": a.ffe(), "queues": qs, "caps": a.e.Caps}
}
func (a *app) handler() http.Handler {
	sub, _ := fs.Sub(web, "web")
	files := http.FileServer(http.FS(sub))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != a.hostAddr() {
			http.Error(w, "Host", 403)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			files.ServeHTTP(w, r)
			return
		}
		if r.Method == "POST" && strings.Split(r.Header.Get("Content-Type"), ";")[0] != "application/json" {
			http.Error(w, "JSON required", 415)
			return
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32768))
		dec.DisallowUnknownFields()
		decode := func(v any) error {
			if dec.Decode(v) != nil || dec.Decode(new(any)) != io.EOF {
				return errors.New("请求格式错误")
			}
			return nil
		}
		var err error
		var out any = true
		switch r.Method + " " + r.URL.Path {
		case "GET /api/state":
			out = a.state()
		case "GET /api/limits":
			out = a.limits()
		case "GET /api/devices":
			a.Lock()
			lan := a.cfg.LAN
			a.Unlock()
			peers := a.peers(lan)
			a.host.nameDevices(r.Context(), peers)
			out = peers
		case "POST /api/config":
			var c Config
			if err = decode(&c); err == nil {
				err = a.change(&c, false, r.Header.Get("If-Match"))
			}
		case "POST /api/flush":
			err = a.update(nil, true)
		case "POST /api/latency-test":
			select {
			case a.testing <- struct{}{}:
				defer func() { <-a.testing }()
			default:
				http.Error(w, "体检中", 429)
				return
			}
			var p struct{ Target string }
			if err = decode(&p); err == nil {
				out, err = latency(r.Context(), p.Target, (&net.Dialer{}).DialContext)
			}
		default:
			http.NotFound(w, r)
			return
		}
		if errors.Is(err, errChanged) {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		if errors.Is(err, errStored) {
			// The file is already durable. Return its new revision and actual
			// per-device state so a caller can distinguish this from rejection.
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusAccepted)
			json.NewEncoder(w).Encode(a.limits())
			return
		}
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(out)
	})
}

// Main runs the smart-qos applet using a local FlagSet so it composes cleanly in zteplus-box.
func Main() {
	flags := flag.NewFlagSet("smart-qos", flag.ContinueOnError)
	listen := flags.String("listen", defaultListenAddr(), "HTTP listen address")
	flushMode := flags.Bool("flush", false, "flush QoS rules and exit")
	statusMode := flags.Bool("status", false, "print current status and exit")
	limitsAPI := flags.Bool("limits-api", false, "print the supported device limits API version and exit")
	if err := flags.Parse(os.Args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		os.Exit(2)
	}
	if *limitsAPI {
		fmt.Println(1)
		return
	}
	dir, data := os.Getenv("RPKG_RUNTIME_DIR"), os.Getenv("RPKG_DATA_DIR")
	if dir == "" || data == "" {
		log.Fatal("缺少 RPKG 目录")
	}
	listenAddr := strings.TrimSpace(*listen)
	if listenAddr == "" {
		listenAddr = defaultListenAddr()
	}
	a := &app{
		dir:        dir,
		config:     data + "/config.json",
		listenHost: listenAddr,
		host:       newHostBridge(),
		e:          Engine{Run: runner, Attach: attach, Path: dir + "/applied.json"},
		read:       read,
		peers:      devices,
		count:      countTCP,
		list:       interfaces,
		ffe:        ffe,
		testing:    make(chan struct{}, 1),
	}
	if *flushMode {
		time.AfterFunc(4300*time.Millisecond, func() { os.Exit(1) })
		if err := a.locked(func() error {
			if os.Getenv("QOS_STOP") == "1" {
				return a.e.Flush()
			}
			return errors.Join(atomicJSON(dir+"/paused", true), a.e.Flush())
		}); err != nil {
			log.Fatal(err)
		}
		return
	}
	c, err := load(a.config)
	if err != nil {
		a.problem = "配置无效"
		c = defaults()
	}
	a.cfg = c
	if *statusMode {
		w := a.detect()
		if c.Mode == "tcp_only" {
			fmt.Printf("智能流控 启用=%t 仅限连接数 WAN=%s LAN=%s\n", c.Enabled && !a.paused(), w, c.LAN)
			return
		}
		ok := false
		if c.Enabled && !a.paused() && wanOK(w) {
			ok, _ = a.e.owned(w)
		}
		fmt.Printf("智能流控 启用=%t 上行队列=%t WAN=%s LAN=%s 上行=%d Mbps 下行=%d Mbps 余量=%d%% FFE=%s\n", c.Enabled && !a.paused(), ok, w, c.LAN, c.Up, c.Down, c.Reserve, ffe())
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	server := http.Server{Addr: listenAddr, Handler: a.handler(), ReadTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16384}
	go func() { <-ctx.Done(); server.Close() }()
	go func() {
		tick := time.NewTicker(5 * time.Second)
		defer tick.Stop()
		for step := 0; ; step++ {
			if step%3 == 0 || a.hasTCP() {
				_ = a.update(nil, false)
			}
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	}()
	if err := server.ListenAndServe(); err != http.ErrServerClosed {
		log.Fatal(err)
	}
}
