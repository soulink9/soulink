package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func runSoulink(t *testing.T, args ...string) (string, error) {
	t.Helper()
	root := newRootCmd()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetIn(strings.NewReader(""))
	root.SetArgs(args)
	err := root.Execute()
	return out.String(), err
}

func TestTunnelDomainCommands(t *testing.T) {
	cloudTestEnv(t)
	const fixtureToken = "sk_tunnel_fixture"
	var mu sync.Mutex
	var deleted string
	var lockedName string
	var empty atomic.Bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+fixtureToken {
			t.Errorf("unexpected auth: %q", r.Header.Get("Authorization"))
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /_soulink/api/me/subdomains":
			if empty.Load() {
				fmt.Fprint(w, `{"subdomains":[],"max":0,"temporary":[]}`)
				return
			}
			fmt.Fprint(w, `{"subdomains":[{"name":"jason","created_at":"2026-12-20T10:00:00Z","online":true,"url":"https://jason.tunnel.example"},{"name":"blog","created_at":"2026-12-21T09:00:00Z","online":false,"url":"https://blog.tunnel.example"}],"max":3,"temporary":[{"name":"demo-jason","suffix":"jason","opened_at":"2026-12-22T12:00:00Z","url":"https://demo-jason.tunnel.example"}]}`)
		case "POST /_soulink/api/me/subdomains":
			var body struct{ Name string }
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("bad body: %v", err)
			}
			mu.Lock()
			lockedName = body.Name
			mu.Unlock()
			switch body.Name {
			case "taken":
				w.WriteHeader(http.StatusConflict)
				fmt.Fprint(w, `{"error":"subdomain already reserved"}`)
				return
			case "full":
				w.WriteHeader(http.StatusForbidden)
				fmt.Fprint(w, `{"error":"reserved subdomain quota reached"}`)
				return
			}
			fmt.Fprintf(w, `{"name":%q,"created_at":"2026-12-23T01:00:00Z","online":false,"url":"https://%s.tunnel.example"}`, body.Name, body.Name)
		case "DELETE /_soulink/api/me/subdomains/mysite":
			mu.Lock()
			deleted = "mysite"
			mu.Unlock()
			fmt.Fprint(w, `{"ok":true}`)
		case "DELETE /_soulink/api/me/subdomains/missing":
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"error":"not found"}`)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	base := []string{"--tunnel-server", srv.URL, "--tunnel-token", fixtureToken}
	args := func(rest ...string) []string { return append(append([]string{}, base...), rest...) }

	out, err := runSoulink(t, args("tunnel", "domain", "list")...)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"固定子域名（2/3）", "jason", "在线", "blog", "离线", "https://jason.tunnel.example", "可用临时后缀：-jason、-blog", "临时域名格式", "在线临时子域名（1）", "demo-jason", "https://demo-jason.tunnel.example"} {
		if !strings.Contains(out, want) {
			t.Fatalf("domain list missing %q:\n%s", want, out)
		}
	}
	out, err = runSoulink(t, args("tunnel", "domain", "list", "--json")...)
	if err != nil || !json.Valid([]byte(out)) || !strings.Contains(out, `"suffix": "jason"`) || !strings.Contains(out, `"max": 3`) {
		t.Fatalf("domain list json err=%v out=%s", err, out)
	}

	empty.Store(true)
	out, err = runSoulink(t, args("tunnel", "domain", "list")...)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"当前等级不可锁定", "暂无已锁定子域名", "尚无可用临时后缀"} {
		if !strings.Contains(out, want) {
			t.Fatalf("empty domain list missing %q:\n%s", want, out)
		}
	}
	empty.Store(false)

	out, err = runSoulink(t, args("tunnel", "domain", "lock", "MySite")...)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"已锁定固定子域名：mysite", "https://mysite.tunnel.example", "-mysite", "demo-mysite"} {
		if !strings.Contains(out, want) {
			t.Fatalf("domain lock missing %q:\n%s", want, out)
		}
	}
	mu.Lock()
	gotLocked := lockedName
	mu.Unlock()
	if gotLocked != "mysite" {
		t.Fatalf("locked name = %q, want mysite (lowercased)", gotLocked)
	}
	out, err = runSoulink(t, args("tunnel", "domain", "lock", "mysite", "--json")...)
	if err != nil || !json.Valid([]byte(out)) || !strings.Contains(out, `"name": "mysite"`) {
		t.Fatalf("domain lock json err=%v out=%s", err, out)
	}
	if _, err := runSoulink(t, args("tunnel", "domain", "lock", "taken")...); err == nil || !strings.Contains(err.Error(), "subdomain already reserved") {
		t.Fatalf("taken lock err=%v", err)
	}
	if _, err := runSoulink(t, args("tunnel", "domain", "lock", "full")...); err == nil || !strings.Contains(err.Error(), "quota") {
		t.Fatalf("full lock err=%v", err)
	}

	if _, err := runSoulink(t, args("tunnel", "domain", "release", "mysite")...); err == nil || exitCodeOf(err) != exitUsage || !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("release without yes err=%v code=%d", err, exitCodeOf(err))
	}
	out, err = runSoulink(t, args("tunnel", "domain", "release", "mysite", "--yes")...)
	if err != nil || !strings.Contains(out, "已释放固定子域名：mysite") {
		t.Fatalf("release err=%v out=%s", err, out)
	}
	mu.Lock()
	if deleted != "mysite" {
		t.Errorf("release not sent: %q", deleted)
	}
	mu.Unlock()
	out, err = runSoulink(t, args("tunnel", "domain", "release", "mysite", "--yes", "--json")...)
	if err != nil || !json.Valid([]byte(out)) || !strings.Contains(out, `"ok": true`) {
		t.Fatalf("release json err=%v out=%s", err, out)
	}
	if _, err := runSoulink(t, args("tunnel", "domain", "release", "missing", "--yes")...); err == nil || exitCodeOf(err) != exitConflict || !strings.Contains(err.Error(), "未找到") {
		t.Fatalf("release missing err=%v code=%d", err, exitCodeOf(err))
	}
}

func TestTunnelDomainCommandsRegistered(t *testing.T) {
	root := newRootCmd()
	for _, path := range [][]string{{"tunnel", "domain"}, {"tunnel", "domain", "list"}, {"tunnel", "domain", "lock"}, {"tunnel", "domain", "release"}} {
		cmd, _, err := root.Find(path)
		if err != nil || cmd == nil || cmd.Name() != path[len(path)-1] {
			t.Fatalf("command %v not registered: %v", path, err)
		}
	}
}
