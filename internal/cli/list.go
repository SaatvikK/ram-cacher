package cli

import (
	"fmt"
	"strconv"
	"text/tabwriter"
)

func list(args []string, e *env) int {
	if len(args) != 0 {
		fmt.Fprintln(e.errOut, "usage: ram-cacher list")
		return 2
	}

	services, err := loadServices(e.path)
	if err != nil {
		fmt.Fprintf(e.errOut, "ram-cacher list: %v\n", err)
		return 1
	}
	if len(services) == 0 {
		fmt.Fprintf(e.out, "No services registered in %s. Add one with ram-cacher add.\n", e.path)
		return 0
	}

	var units []string
	for _, s := range services {
		units = append(units, s.SystemdName)
	}
	states, err := e.systemd(units)
	if err != nil {
		// still worth showing what's registered
		fmt.Fprintf(e.errOut, "ram-cacher list: can't read systemd state: %v\n", err)
	}

	w := tabwriter.NewWriter(e.out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "UNIT\tNAME\tPORT\tPROXY\tSTATE\tMEM\tMEM_R\tFU\tAVG COLD START")
	for _, s := range services {
		state, mem := "?", "-"
		if states != nil {
			st, ok := states[s.SystemdName]
			switch {
			case !ok:
				state = "?"
			case st.LoadState != "loaded":
				state = st.LoadState
			case st.Active:
				state = "running"
			default:
				state = "stopped"
			}
			if st.Active && st.HasMem {
				mem = mib(int(st.MemKiB))
			}
		}

		memR := "-"
		if s.MemR > 0 {
			memR = mib(s.MemR)
		}

		cold := "-"
		if len(s.CS) > 0 {
			sum := 0
			for _, ms := range s.CS {
				sum += ms
			}
			cold = strconv.Itoa(sum/len(s.CS)) + " ms"
		}

		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%d\t%s\n",
			s.SystemdName, s.Name, s.Port, s.ProxyP, state, mem, memR, s.FU, cold)
	}
	w.Flush()
	return 0
}

// mib formats a KiB figure as MiB.
func mib(kib int) string {
	return strconv.Itoa((kib+512)/1024) + " MiB"
}
