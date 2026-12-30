package cli

import (
	"bytes"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/SaatvikK/ram-cacher/internal/cache"
)

// testEnv gives a temp services.json with the given entries and a fake systemd in which
// every unit in loaded exists.
func testEnv(t *testing.T, services []cache.Service, loaded ...string) (*env, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "services.json")
	if services != nil {
		if err := cache.WriteServices(path, services); err != nil {
			t.Fatal(err)
		}
	}
	var out, errOut bytes.Buffer
	e := &env{
		in:     strings.NewReader(""),
		out:    &out,
		errOut: &errOut,
		path:   path,
		systemd: func(units []string) (map[string]unitState, error) {
			m := map[string]unitState{}
			for _, u := range units {
				m[u] = unitState{LoadState: "not-found"}
			}
			for _, u := range loaded {
				m[u] = unitState{LoadState: "loaded"}
			}
			return m, nil
		},
	}
	return e, &out, &errOut
}

func read(t *testing.T, e *env) []cache.Service {
	t.Helper()
	s, err := loadServices(e.path)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// freePort returns a port nothing is listening on right now.
func freePort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := strconv.Itoa(l.Addr().(*net.TCPAddr).Port)
	l.Close()
	return p
}

var existing = cache.Service{SystemdName: "memos.service", Name: "Memos", Port: "5230", ProxyP: "15230", CS: []int{}, MemSamples: []int{}}

func TestAddAllFlagsCreatesFile(t *testing.T) {
	e, out, errOut := testEnv(t, nil, "app.service")
	pp := freePort(t)
	code := dispatch([]string{"add", "--unit", "app", "--port", "8000", "--proxyp", pp, "--ram", "300", "--description", "an app"}, e)
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errOut)
	}
	got := read(t, e)
	if len(got) != 1 {
		t.Fatalf("want 1 service, got %d", len(got))
	}
	s := got[0]
	if s.SystemdName != "app.service" || s.Name != "app" || s.Port != "8000" || s.ProxyP != pp ||
		s.Description != "an app" || s.MemR != 300*1024 || s.FU != 0 || len(s.CS) != 0 || len(s.MemSamples) != 0 {
		t.Fatalf("wrong entry: %+v", s)
	}
	raw, _ := os.ReadFile(e.path)
	if !strings.Contains(string(raw), `"cs": []`) || !strings.Contains(string(raw), `"mem_samples": []`) {
		t.Errorf("cs/mem_samples should be written as [] not null:\n%s", raw)
	}
	if !strings.Contains(out.String(), "Registered app.service") {
		t.Errorf("stdout: %s", out)
	}
	logged := todaysLog(t, e)
	if !strings.Contains(logged, "[cli] added app.service") || !strings.Contains(logged, "mem_r 300 MiB") {
		t.Errorf("log file should record the add: %q", logged)
	}
	if errOut.Len() != 0 {
		t.Errorf("add should log to the file only, not the terminal: %q", errOut)
	}
}

// todaysLog returns the day's log file next to e's services.json ("" if there isn't one).
func todaysLog(t *testing.T, e *env) string {
	t.Helper()
	b, _ := os.ReadFile(filepath.Join(filepath.Dir(e.path), "logs", time.Now().Format("2006-01-02")+".log"))
	return string(b)
}

func TestAddPrompts(t *testing.T) {
	e, _, errOut := testEnv(t, []cache.Service{existing}, "app.service")
	e.interactive = true
	pp := freePort(t)
	// unit, port, proxyp, ram, name (blank = default), description
	e.in = strings.NewReader("app.service\n8000\n" + pp + "\n256\n\nnotes app\n")
	if code := dispatch([]string{"add"}, e); code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errOut)
	}
	got := read(t, e)
	if len(got) != 2 || got[0].SystemdName != "memos.service" {
		t.Fatalf("existing entry lost or reordered: %+v", got)
	}
	s := got[1]
	if s.Name != "app" || s.Description != "notes app" || s.MemR != 256*1024 || s.ProxyP != pp {
		t.Fatalf("wrong entry: %+v", s)
	}
}

func TestAddPromptsOnlyForMissing(t *testing.T) {
	e, out, errOut := testEnv(t, nil, "app.service")
	e.interactive = true
	pp := freePort(t)
	e.in = strings.NewReader("128\n") // only --ram missing (name/description given)
	code := dispatch([]string{"add", "--unit", "app", "--port", "8000", "--proxyp", pp, "--name", "App", "--description", ""}, e)
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errOut)
	}
	if strings.Contains(out.String(), "Systemd user unit") || !strings.Contains(out.String(), "MiB") {
		t.Errorf("should prompt for ram only, got: %s", out)
	}
	if s := read(t, e)[0]; s.Name != "App" || s.MemR != 128*1024 {
		t.Fatalf("wrong entry: %+v", s)
	}
}

// every required flag given: no prompts, even on a terminal
func TestAddNoPromptWhenRequiredGiven(t *testing.T) {
	e, out, errOut := testEnv(t, nil, "app.service")
	e.interactive = true // e.in is empty: any prompt would fail with "input ended"
	if code := dispatch([]string{"add", "--unit", "app", "--port", "8000", "--proxyp", freePort(t), "--ram", "64"}, e); code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errOut)
	}
	if strings.Contains(out.String(), ": ") && strings.Contains(out.String(), "Display name") {
		t.Errorf("should not prompt: %s", out)
	}
	if s := read(t, e)[0]; s.Name != "app" || s.Description != "" {
		t.Fatalf("wrong entry: %+v", s)
	}
}

func TestAddInputEndsEarly(t *testing.T) {
	e, _, errOut := testEnv(t, nil, "app.service")
	e.interactive = true
	e.in = strings.NewReader("app\n8000\n")
	if code := dispatch([]string{"add"}, e); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	if !strings.Contains(errOut.String(), "input ended") {
		t.Errorf("stderr: %s", errOut)
	}
}

func TestAddNotInteractiveMissing(t *testing.T) {
	e, _, errOut := testEnv(t, nil, "app.service")
	if code := dispatch([]string{"add", "--unit", "app", "--port", "8000"}, e); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	if !strings.Contains(errOut.String(), "--proxyp, --ram") {
		t.Errorf("should name missing flags, stderr: %s", errOut)
	}
	if _, err := os.Stat(e.path); err == nil {
		t.Error("file should not have been created")
	}
}

func TestAddRejects(t *testing.T) {
	pp := freePort(t)
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"duplicate unit", []string{"--unit", "memos", "--port", "9000", "--proxyp", pp, "--ram", "10"}, "already registered"},
		{"port clashes with port", []string{"--unit", "app", "--port", "5230", "--proxyp", pp, "--ram", "10"}, "port 5230 is already used by memos.service"},
		{"port clashes with proxyp", []string{"--unit", "app", "--port", "15230", "--proxyp", pp, "--ram", "10"}, "port 15230 is already used"},
		{"proxyp clashes with port", []string{"--unit", "app", "--port", "9000", "--proxyp", "5230", "--ram", "10"}, "port 5230 is already used"},
		{"leading zero still clashes", []string{"--unit", "app", "--port", "05230", "--proxyp", pp, "--ram", "10"}, "port 5230 is already used"},
		{"port equals proxyp", []string{"--unit", "app", "--port", pp, "--proxyp", pp, "--ram", "10"}, "the proxy needs its own port"},
		{"bad port", []string{"--unit", "app", "--port", "http", "--proxyp", pp, "--ram", "10"}, "--port"},
		{"port out of range", []string{"--unit", "app", "--port", "70000", "--proxyp", pp, "--ram", "10"}, "--port"},
		{"zero ram", []string{"--unit", "app", "--port", "9000", "--proxyp", pp, "--ram", "0"}, "--ram"},
		{"bad ram", []string{"--unit", "app", "--port", "9000", "--proxyp", pp, "--ram", "1.5G"}, "--ram"},
		{"unit not found", []string{"--unit", "nope", "--port", "9000", "--proxyp", pp, "--ram", "10"}, `load state "not-found"`},
		{"stray argument", []string{"app.service"}, "unexpected argument"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e, _, errOut := testEnv(t, []cache.Service{existing}, "app.service", "memos.service")
			code := dispatch(append([]string{"add"}, c.args...), e)
			if code == 0 {
				t.Fatal("should have failed")
			}
			if !strings.Contains(errOut.String(), c.want) {
				t.Errorf("stderr %q should contain %q", errOut, c.want)
			}
			if got := read(t, e); len(got) != 1 {
				t.Errorf("file changed: %+v", got)
			}
			if l := todaysLog(t, e); l != "" {
				t.Errorf("a refused add shouldn't log a change: %q", l)
			}
		})
	}
}

func TestAddProxyPortInUse(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	busy := strconv.Itoa(l.Addr().(*net.TCPAddr).Port)

	e, _, errOut := testEnv(t, nil, "app.service")
	if code := dispatch([]string{"add", "--unit", "app", "--port", "9000", "--proxyp", busy, "--ram", "10"}, e); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	if !strings.Contains(errOut.String(), "already listening") {
		t.Errorf("stderr: %s", errOut)
	}
}

// a registered proxy port answering means ram-cacher is running: add and remove refuse
func TestRefuseWhileRunning(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	running := existing
	running.ProxyP = strconv.Itoa(l.Addr().(*net.TCPAddr).Port)

	for _, args := range [][]string{
		{"add", "--unit", "app", "--port", "9000", "--proxyp", freePort(t), "--ram", "10"},
		{"remove", "memos"},
	} {
		e, _, errOut := testEnv(t, []cache.Service{running}, "app.service")
		e.interactive = true // must refuse before prompting
		if code := dispatch(args, e); code != 1 {
			t.Fatalf("%v: exit %d, want 1", args, code)
		}
		if !strings.Contains(errOut.String(), "seems to be running") {
			t.Errorf("%v: stderr: %s", args, errOut)
		}
		if got := read(t, e); len(got) != 1 {
			t.Errorf("%v: file changed", args)
		}
	}
}

func TestRemove(t *testing.T) {
	other := cache.Service{SystemdName: "app.service", Port: "9000", ProxyP: "19000"}
	e, out, errOut := testEnv(t, []cache.Service{existing, other})
	if code := dispatch([]string{"remove", "memos"}, e); code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errOut)
	}
	got := read(t, e)
	if len(got) != 1 || got[0].SystemdName != "app.service" {
		t.Fatalf("wrong services left: %+v", got)
	}
	if !strings.Contains(out.String(), "wasn't stopped") {
		t.Errorf("stdout: %s", out)
	}
	if !strings.Contains(todaysLog(t, e), "[cli] removed memos.service") {
		t.Errorf("log file should record the remove: %q", todaysLog(t, e))
	}

	if code := dispatch([]string{"remove", "memos.service"}, e); code != 1 {
		t.Fatalf("removing again: exit %d, want 1", code)
	}
	if !strings.Contains(errOut.String(), "isn't registered") {
		t.Errorf("stderr: %s", errOut)
	}
	if code := dispatch([]string{"remove"}, e); code != 2 {
		t.Fatalf("no argument: exit %d, want 2", code)
	}
}

func TestList(t *testing.T) {
	a := cache.Service{SystemdName: "a.service", Name: "A", Port: "1", ProxyP: "2", FU: 7, CS: []int{100, 300}, MemR: 2048}
	b := cache.Service{SystemdName: "b.service", Name: "B", Port: "3", ProxyP: "4"}
	c := cache.Service{SystemdName: "c.service", Name: "C", Port: "5", ProxyP: "6"}
	e, out, errOut := testEnv(t, []cache.Service{a, b, c})
	e.systemd = func([]string) (map[string]unitState, error) {
		return map[string]unitState{
			"a.service": {LoadState: "loaded", Active: true, HasMem: true, MemKiB: 3 * 1024},
			"b.service": {LoadState: "loaded"},
			"c.service": {LoadState: "not-found"},
		}, nil
	}
	if code := dispatch([]string{"list"}, e); code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errOut)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 4 {
		t.Fatalf("want header + 3 rows:\n%s", out)
	}
	for i, want := range [][]string{
		{"a.service", "running", "3 MiB", "2 MiB", "7", "200 ms"},
		{"b.service", "stopped", "-", "-", "0", "-"},
		{"c.service", "not-found"},
	} {
		f := strings.Fields(lines[i+1])
		for _, w := range want {
			found := false
			for j := range f {
				if strings.Join(f[j:min(j+len(strings.Fields(w)), len(f))], " ") == w {
					found = true
				}
			}
			if !found {
				t.Errorf("row %d %q missing %q", i, lines[i+1], w)
			}
		}
	}
}

func TestListEmpty(t *testing.T) {
	e, out, _ := testEnv(t, nil)
	if code := dispatch([]string{"list"}, e); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(out.String(), "No services registered") {
		t.Errorf("stdout: %s", out)
	}
}

func TestDispatch(t *testing.T) {
	e, out, errOut := testEnv(t, nil)
	if code := dispatch(nil, e); code != 2 || !strings.Contains(errOut.String(), "Usage:") {
		t.Errorf("no args: exit %d", code)
	}
	if code := dispatch([]string{"help"}, e); code != 0 || !strings.Contains(out.String(), "Usage:") {
		t.Errorf("help: exit %d", code)
	}
	if code := dispatch([]string{"frobnicate"}, e); code != 2 || !strings.Contains(errOut.String(), `unknown command "frobnicate"`) {
		t.Errorf("unknown: exit %d", code)
	}
}
