package cli

import (
	"fmt"
	"slices"

	"github.com/SaatvikK/ram-cacher/internal/cache"
)

func remove(args []string, e *env) int {
	if len(args) != 1 {
		fmt.Fprintln(e.errOut, "usage: ram-cacher remove <unit>")
		return 2
	}
	unit := unitName(args[0])

	fail := func(err error) int {
		fmt.Fprintf(e.errOut, "ram-cacher remove: %v\n", err)
		return 1
	}

	services, err := loadServices(e.path)
	if err != nil {
		return fail(err)
	}
	if err := refuseIfRunning(services); err != nil {
		return fail(err)
	}

	kept := slices.DeleteFunc(slices.Clone(services), func(s cache.Service) bool {
		return s.SystemdName == unit
	})
	if len(kept) == len(services) {
		return fail(fmt.Errorf("%s isn't registered in %s", unit, e.path))
	}

	if err := cache.WriteServices(e.path, kept); err != nil {
		return fail(err)
	}

	logToFile(e.path, "[cli] removed %s from %s", unit, e.path)
	fmt.Fprintf(e.out, "Removed %s from %s. RAM Cacher won't touch it any more; it wasn't stopped, so it's in whatever state it was.\n", unit, e.path)
	return 0
}
