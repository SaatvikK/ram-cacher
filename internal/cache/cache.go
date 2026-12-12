package cache

import (
	"log"
	"net"
	"net/http"
	"os/exec"
	"time"
)

func Cacher(port string, req *http.Request) (bool, string) {

	// check if the service is already up or not
	if checkService(port) == true {
		log.Println("HIT: Service already up, releasing request.")
		return true, ""
	}

	// spin it up if not
	log.Println("MISS: Spinning up service now.")

	up := make(chan bool, 1)

	// calculate memory required by the service on average
	memR := 262144 // estimated memory this service would take

	out, err, memA := availableMemory()
	if out == false {
		return out, err
	}

	toFree := memR - memA




	go spinner(port, req, up)

	<-up
}

func evict(memDiff int, policy ) {
	ctr := 0

	for ctr < memDiff {
		// call eviction policy
		polRes := "1" // pid
		
	}
}

func checkService(port string) bool {
	_, err := net.DialTimeout("tcp", "127.0.0.1:"+port, 100*time.Millisecond)

	if err != nil {
		return false // miss
	}
	return true // hit
}

func spinner(port string, req *http.Request, up chan bool) bool {
	cmd := exec.CommandContext(req.Context(), "systemd-run", "--user", "--unit=scratch-api", "--collect", "--quiet", "python3", "/home/hermes/shared/scratch-api.py")
	out, err := cmd.CombinedOutput()

	if err != nil {
		log.Println("Issue with spinning up service on port" + port + ".")
		log.Println(out)
		up <- false
	}

	// now keep calling checkService until we get confirmation
	timestart := time.Now()

	for time.Since(timestart) < 200*time.Millisecond {
		if checkService(port) == true {
			log.Println("Service up.")
			up <- true
			return true
		}
	}

	log.Println("Failed to spin  up service.")
	up <- false
	return false
}
