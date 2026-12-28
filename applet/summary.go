package applet

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

type summaryPayload struct {
	Text    string            `json:"text"`
	Metrics map[string]string `json:"metrics,omitempty"`
}

type hostBridge struct {
	base   string
	token  string
	client *http.Client
	mu     sync.Mutex
	last   string
}

func newHostBridge() *hostBridge {
	base := strings.TrimRight(strings.TrimSpace(os.Getenv("RPKG_HOST_API")), "/")
	tok := strings.TrimSpace(os.Getenv("RPKG_HOST_TOKEN"))
	if base == "" || tok == "" {
		return nil
	}
	return &hostBridge{
		base:  base,
		token: tok,
		client: &http.Client{
			Transport:     &http.Transport{Proxy: nil, DisableKeepAlives: true},
			Timeout:       4 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

func isLoopbackHTTP(req *http.Request) bool {
	if req == nil || req.URL == nil || req.URL.Scheme != "http" {
		return false
	}
	h := req.URL.Hostname()
	return h == "127.0.0.1" || h == "::1" || h == "localhost"
}

// Only enrich the UI snapshot. Never change ARP ownership or put a host
// request on the background traffic control path.
func (r *hostBridge) nameDevices(ctx context.Context, peers []Device) {
	if r == nil || len(peers) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.base+"/v1/devices", nil)
	if err != nil || !isLoopbackHTTP(req) {
		return
	}
	req.Header.Set("Authorization", "Bearer "+r.token)
	resp, err := r.client.Do(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	type entry struct {
		MAC, Alias, Hostname, Vendor string
		Internal                     bool
	}
	var snapshot struct {
		OK      bool
		Devices []entry
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&snapshot) != nil || !snapshot.OK {
		return
	}
	byMAC := make(map[string]entry, len(snapshot.Devices))
	for _, d := range snapshot.Devices {
		if !d.Internal {
			byMAC[strings.ToLower(d.MAC)] = d
		}
	}
	for i, p := range peers {
		d := byMAC[strings.ToLower(p.MAC)]
		for _, name := range []string{d.Alias, d.Hostname, p.Name, d.Vendor} {
			if name = strings.TrimSpace(name); name != "" && name != "*" {
				peers[i].Name = name
				break
			}
		}
	}
}

func (r *hostBridge) Report(p summaryPayload) {
	if r == nil {
		return
	}
	body, err := json.Marshal(p)
	if err != nil {
		return
	}
	key := string(body)
	r.mu.Lock()
	if key == r.last {
		r.mu.Unlock()
		return
	}
	r.mu.Unlock()
	req, err := http.NewRequest(http.MethodPost, r.base+"/v1/summary", bytes.NewReader(body))
	if err != nil || !isLoopbackHTTP(req) {
		return
	}
	req.Header.Set("Authorization", "Bearer "+r.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := r.client.Do(req)
	if err != nil {
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
	resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		r.mu.Lock()
		r.last = key
		r.mu.Unlock()
	}
}
