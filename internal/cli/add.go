package cli

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/SaatvikK/ram-cacher/internal/cache"
)

func add(args []string, e *env) int {
	fs := flag.NewFlagSet("add", flag.ContinueOnError)
	fs.SetOutput(e.errOut)
	fs.Usage = func() { fmt.Fprint(e.errOut, usage) }
	unit := fs.String("unit", "", "")
	port := fs.String("port", "", "")
	proxyp := fs.String("proxyp", "", "")
	ram := fs.String("ram", "", "")
	name := fs.String("name", "", "")
	desc := fs.String("description", "", "")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(e.errOut, "ram-cacher add: unexpected argument %q (every field is a flag, e.g. --unit %s)\n", fs.Arg(0), fs.Arg(0))
		return 2
	}

	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })

	fail := func(err error) int {
		fmt.Fprintf(e.errOut, "ram-cacher add: %v\n", err)
		return 1
	}

	// check first, so nobody is asked questions only to be refused at the end
	services, err := loadServices(e.path)
	if err != nil {
		return fail(err)
	}
	if err := refuseIfRunning(services); err != nil {
		return fail(err)
	}

	// fill in anything not given on the command line
	required := []struct {
		flag   string
		value  *string
		prompt string
	}{
		{"unit", unit, "Systemd user unit (e.g. memos.service)"},
		{"port", port, "Port the service listens on"},
		{"proxyp", proxyp, "Port RAM Cacher should listen on for it"},
		{"ram", ram, "RAM it uses when running, in MiB (a first estimate)"},
	}
	allGiven := true
	for _, f := range required {
		allGiven = allGiven && set[f.flag]
	}
	// prompt only when something required is missing; then offer name and description too
	if e.interactive && !allGiven {
		r := bufio.NewReader(e.in)
		for _, f := range required {
			if !set[f.flag] {
				if *f.value, err = ask(r, e.out, f.prompt, ""); err != nil {
					return fail(err)
				}
			}
		}
		if !set["name"] {
			if *name, err = ask(r, e.out, "Display name", strings.TrimSuffix(unitName(*unit), ".service")); err != nil {
				return fail(err)
			}
		}
		if !set["description"] {
			if *desc, err = ask(r, e.out, "Description (optional)", ""); err != nil {
				return fail(err)
			}
		}
	} else if !allGiven {
		var missing []string
		for _, f := range required {
			if !set[f.flag] {
				missing = append(missing, "--"+f.flag)
			}
		}
		if len(missing) > 0 {
			return fail(fmt.Errorf("missing %s (not asking, since input isn't a terminal)", strings.Join(missing, ", ")))
		}
	}

	// validate
	s := cache.Service{
		SystemdName: unitName(*unit),
		Name:        strings.TrimSpace(*name),
		Description: strings.TrimSpace(*desc),
		CS:          []int{},
		MemSamples:  []int{},
	}
	if s.SystemdName == "" {
		return fail(errors.New("the unit name can't be empty"))
	}
	if s.Name == "" {
		s.Name = strings.TrimSuffix(s.SystemdName, ".service")
	}
	if s.Port, err = parsePort(*port); err != nil {
		return fail(fmt.Errorf("--port: %w", err))
	}
	if s.ProxyP, err = parsePort(*proxyp); err != nil {
		return fail(fmt.Errorf("--proxyp: %w", err))
	}
	if s.Port == s.ProxyP {
		return fail(fmt.Errorf("--port and --proxyp are both %s: the proxy needs its own port", s.Port))
	}
	mib, err := strconv.Atoi(strings.TrimSpace(*ram))
	if err != nil || mib <= 0 {
		return fail(fmt.Errorf("--ram: %q is not a whole number of MiB above 0", *ram))
	}
	s.MemR = mib * 1024 // services.json keeps memory in KiB

	for _, other := range services {
		if other.SystemdName == s.SystemdName {
			return fail(fmt.Errorf("%s is already registered (ram-cacher remove %s first to change it)", s.SystemdName, s.SystemdName))
		}
		for _, p := range []string{s.Port, s.ProxyP} {
			if samePort(p, other.Port) || samePort(p, other.ProxyP) {
				return fail(fmt.Errorf("port %s is already used by %s", p, other.SystemdName))
			}
		}
	}
	if listening(s.ProxyP) {
		return fail(fmt.Errorf("something is already listening on --proxyp %s, so ram-cacher couldn't use it", s.ProxyP))
	}

	states, err := e.systemd([]string{s.SystemdName})
	if err != nil {
		return fail(err)
	}
	if st := states[s.SystemdName]; st.LoadState != "loaded" {
		return fail(fmt.Errorf("systemd user unit %s can't be used (load state %q). It needs a unit file that systemctl --user can start", s.SystemdName, st.LoadState))
	}

	if err := cache.WriteServices(e.path, append(services, s)); err != nil {
		return fail(err)
	}

	logToFile(e.path, "[cli] added %s to %s: port %s, proxy port %s, mem_r %d MiB (estimate), name %q", s.SystemdName, e.path, s.Port, s.ProxyP, mib, s.Name)
	fmt.Fprintf(e.out, "Registered %s: clients use port %s, the service runs on %s, starting estimate %d MiB.\n", s.SystemdName, s.ProxyP, s.Port, mib)
	fmt.Fprintf(e.out, "Saved to %s. Start (or restart) ram-cacher run to pick it up.\n", e.path)
	return 0
}

// ask prints prompt and reads one line. An empty answer gives def.
func ask(r *bufio.Reader, out io.Writer, prompt, def string) (string, error) {
	if def != "" {
		fmt.Fprintf(out, "%s [%s]: ", prompt, def)
	} else {
		fmt.Fprintf(out, "%s: ", prompt)
	}
	line, err := r.ReadString('\n')
	if err != nil && !(errors.Is(err, io.EOF) && line != "") {
		if errors.Is(err, io.EOF) {
			return "", errors.New("input ended before every field was given")
		}
		return "", err
	}
	if line = strings.TrimSpace(line); line == "" {
		return def, nil
	}
	return line, nil
}
