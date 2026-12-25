package cache

import "slices"

// FAASCACHE PAPER: https://homes.luddy.indiana.edu/prateeks/papers/faascache-asplos21.pdf

// GDSF = Greedy-Dual-Size-Frequency (Cherkasova, HP Labs tech report HPL-98-69, 1998).:
/*
	For some cached object i:
		H_i = L + (F_i * C_i)/S_i

	Where:
		H_i is the priority
		F_i is the frequency of use
		C_i is the 'cost' of a miss on i
		S_i is the size of i
		L is the global inflation value


	Whenever the object is used, H_i is recomputed in terms of the latest L.

	**The eviction policy evicts the item with the smallest H**
*/

/*
In FAASCACHE terms, for some container i:
	P_i = Clk_i + (F_i * C_i)/S_i
Where:
	P_i is the priority

	C_i is the time spent cold-starting the container.

	Clk_i is the global inflation value, i.e. the last time the object was used.
		After evicting container i, Clk_i = P_i. If several containers were evicted then
		Clk_i = max_{i \in E} {P_i} (where E is the number of containers shut down
		in one go to make room for the incoming container).

*/

var CLK float64

func GDSF(clk float64, freq int, cost int, size int) float64 {
	// cost is in unix
	return clk + float64(freq*cost)/float64(size)
}

func FAASCACHE(services []OnlineService) (OnlineService, float64) {
	var ps []float64 // priorities

	noserv := OnlineService{}

	// Remove any services with MemU == 0. We can't rightfully
	// remove a service of arbitrary memory. Dangerous.
	services = slices.DeleteFunc(services, func(s OnlineService) bool {
		return s.MemU == 0
	})

	if len(services) == 0 {
		return noserv, 0
	}

	for _, service := range services {
		freq := service.Freq
		size := service.MemU

		cost := costAVE(service.CS)

		pi := GDSF(CLK, freq, cost, int(size))
		ps = append(ps, pi)
	}

	idx := slices.Index(ps, slices.Min(ps))

	return services[idx], ps[idx]

}

// costAVE returns the mean of a service's recorded cold-start times (ms), or 0 if it has none yet.
func costAVE(times []int) int {
	if len(times) == 0 {
		return 0
	}

	sum := 0
	for _, t := range times {
		sum += t
	}
	return sum / len(times)
}

// GDSF_L_UPDATE moves the clock up to the highest priority evicted. With nothing evicted
// (e.g. evict failed on its first pass) there's nothing to account for, so it does nothing.
func GDSF_L_UPDATE(priorities []float64) {
	if len(priorities) == 0 {
		return
	}
	CLK = slices.Max(priorities)
}
