// Package cli is RAM Cacher's command line: run, add, remove and list.
package cli

import (
	"fmt"
	"io"
	"os"
	"syscall"
	"unsafe"

	"github.com/SaatvikK/ram-cacher/internal/cache"
)

const usage = `RAM Cacher: run more self-hosted services than your RAM can hold.

Usage:
  ram-cacher run                      start the proxies and the memory watcher
  ram-cacher add [flags]              register a service (asks for anything not given)
  ram-cacher remove <unit>            unregister a service (doesn't stop it)
  ram-cacher list                     show registered services and their state
  ram-cacher help                     show this help

add flags:
  --unit         systemd unit, e.g. memos.service (".service" is added if left off)
  --port         port the service itself listens on
  --proxyp       port RAM Cacher listens on for it; point clients here
  --ram          how much RAM it uses when running, in MiB (a first estimate;
                 the watcher replaces it with measurements)
  --name         display name (default: the unit name)
  --description  short description (optional)

add and remove refuse to run while ram-cacher is running: stop it, make the change,
then start it again so the proxies pick it up.

ram-cacher starts and stops system units, which needs root (or a polkit rule). Run every
command as the same user: if you run "sudo ram-cacher run", use sudo for add and remove too.
`

// env is everything a command touches outside itself, so tests can swap it out.
type env struct {
	in          io.Reader
	out, errOut io.Writer
	path        string // services.json
	interactive bool   // stdin is a terminal, so add may prompt
	// systemd looks up the given units on the systemd system bus.
	systemd func(units []string) (map[string]unitState, error)
}

// Main runs the command in args (os.Args without the program name) and returns the exit code.
func Main(args []string) int {
	e := &env{
		in:          os.Stdin,
		out:         os.Stdout,
		errOut:      os.Stderr,
		path:        cache.ServicesPath(),
		interactive: stdinIsTerminal(),
		systemd:     systemdStates,
	}
	return dispatch(args, e)
}

func dispatch(args []string, e *env) int {
	if len(args) == 0 {
		fmt.Fprint(e.errOut, usage)
		return 2
	}

	switch args[0] {
	case "run":
		return run(args[1:], e)
	case "add":
		return add(args[1:], e)
	case "remove", "rm":
		return remove(args[1:], e)
	case "list", "ls":
		return list(args[1:], e)
	case "help", "-h", "--help", "-help":
		fmt.Fprint(e.out, usage)
		return 0
	default:
		fmt.Fprintf(e.errOut, "ram-cacher: unknown command %q\n\n", args[0])
		fmt.Fprint(e.errOut, usage)
		return 2
	}
}

// stdinIsTerminal asks the kernel whether stdin is a terminal. (Checking for a character
// device isn't enough: /dev/null is one too.)
func stdinIsTerminal() bool {
	var t syscall.Termios
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, os.Stdin.Fd(), syscall.TCGETS, uintptr(unsafe.Pointer(&t)))
	return errno == 0
}
