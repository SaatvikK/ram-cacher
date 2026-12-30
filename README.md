# RAM Cacher

**Run more self-hosted services than your RAM can hold.**

RAM Cacher sits in front of your self-hosted services and keeps them running only while
people are actually using them. When a request comes in for a service that's stopped, it
frees up memory by stopping the services least worth keeping, starts the one you asked for,
and then lets the request through. From the client's side, the request just takes a moment
longer.

It treats your server's RAM like a cache: services are the cached objects, and a request
for a stopped service is a cache miss.

> **Status: early development.** The core pieces work and have been tested on their own
> (probing, starting and stopping services, measuring cold starts, the eviction policy),
> but they aren't wired into the proxy yet. It isn't ready to put in front of real
> services. See [Roadmap](#roadmap).

---

## Why

Lots of people self-host on small VPS instances, and 2 GB is a common size. On a box like
that, memory runs out long before CPU does:

- **You want a lot of services at once:** a web UI, a PDF tool, notes, bots, monitoring…
- **Peaks are far bigger than idle:** when a service actually does work, it can use much
  more than it does sitting idle. Asking Stirling PDF to merge two files was enough to run a
  2 GB box out of memory and kill the request.

Paying for a bigger instance to cover peaks that last a few seconds is wasteful, and they're
too unpredictable to plan around. Most of those services sit idle most of the time anyway,
so there's no need to keep them all in memory at once.

## How it works

![Block diagram: client → reverse proxy → service, with the cache path off the proxy](block-diagram.png)

Every request for a managed service goes through RAM Cacher's reverse proxy:

1. **Probe.** RAM Cacher checks whether the service is answering on its port.
   - **Hit:** it's running, so the request goes straight through.
   - **Miss:** it isn't running, so the request is held while the next steps run.
2. **Make room.** RAM Cacher reads how much memory is available (`MemAvailable` from
   `/proc/meminfo`). If there isn't enough for the service, it asks the eviction policy which
   running service to stop. It stops that one through systemd, and repeats until there's
   enough room.
3. **Start.** It starts the service's systemd unit and waits for its port to answer,
   timing how long the cold start took.
4. **Release.** The held request goes through to the newly started service.

Everything goes through systemd's D-Bus API. Each service's live memory figure comes from
its unit's `MemoryCurrent`, which covers every process in the unit, and stopping a unit takes
all of its processes down with it.

## The eviction policy

RAM Cacher evicts using **Greedy-Dual-Size-Frequency** (GDSF), applied to services the way
[FaasCache](https://homes.luddy.indiana.edu/prateeks/papers/faascache-asplos21.pdf)
(Fuerst & Sharma, ASPLOS 2021) applies it to keeping serverless functions warm. Each running
service $i$ gets a priority:

$$P_i = \text{CLK} + \frac{F_i \cdot C_i}{S_i}$$

| Term | Meaning | Where it comes from |
| --- | --- | --- |
| $F_i$ | Frequency | The number of times RAM Cacher has cold-started the service |
| $C_i$ | Cost of a miss | The average of the service's measured cold-start times, in ms |
| $S_i$ | Size | The service's current memory use, from systemd |
| $\text{CLK}$ | A logical clock | Moves up to the highest priority evicted after each eviction, so services used recently rank above ones last used long ago |

The service with the **lowest** priority is evicted first. In practice, RAM Cacher prefers
to keep services that are:
- **used often** (high $F$)
- **slow to start** (high $C$), because a miss on those costs the most
- **small** (low $S$), because keeping them costs little memory

A few safety rules apply:
- **Only services listed in `services.json` are ever touched.** Anything you don't register,
  such as DNS or the box's own essentials, is left alone completely.
- **A service whose memory use systemd can't report is never evicted.** RAM Cacher won't stop
  something when it can't tell how much memory that would free.

Further reading: Cherkasova, *Improving WWW Proxies Performance with Greedy-Dual-Size-Frequency
Caching Policy* (HP Labs HPL-98-69, 1998); Cao & Irani, *Cost-Aware WWW Proxy Caching
Algorithms* (USITS 1997).

## Configuration

Services are registered in `services.json`, which is looked up next to the binary first and
then in the current directory:

```json
[
  {
    "systemd_name": "stirling-pdf.service",
    "name": "Stirling PDF",
    "port": "8081",
    "description": "Web-based PDF toolkit.",
    "fu": 0,
    "cs": []
  }
]
```

| Field | Meaning |
| --- | --- |
| `systemd_name` | The service's systemd unit, including `.service` |
| `name`, `description` | Human-readable labels |
| `port` | The local port the service listens on, which RAM Cacher probes |
| `fu` | How many times RAM Cacher has cold-started it. **Maintained automatically.** |
| `cs` | Its measured cold-start times in ms. **Maintained automatically.** |

Each service needs a real systemd unit file, so that it can be stopped and started again
whenever it's needed.

### Which services to register

Only register a service if it's fine for it to be stopped when nobody is using it:

- **Request-driven services only.** A stopped service does nothing in the background. Anything
  that has to keep running between requests — a monitor like Uptime Kuma, scheduled jobs, sync,
  notifications — stops doing that work when it's evicted, until the next request starts it
  again. Leave those services out of `services.json` and RAM Cacher will never touch them.
- **Services you don't mind waiting for.** A request to a stopped service waits for its cold
  start. Small apps start in under a second, but larger ones, Java apps especially, can take
  much longer on a small VPS. Only register services you don't mind waiting up to a minute for
  on a cold start.

## Requirements

- Linux with systemd. RAM Cacher manages **system units** (`systemctl start/stop`, not
  `--user`). Reading their state needs no special rights, but starting and stopping them needs
  **root**, or a polkit rule that lets your user manage units. Run every `ram-cacher` command
  as the same user: if you use `sudo ram-cacher run`, use `sudo` for `add` and `remove` too.
- Memory accounting turned on, so systemd can report each unit's memory use. This is the
  default on modern distros that use cgroup v2.
- Go 1.26 or later, to build from source.

## Building

```bash
go build -o ram-cacher .
```

The proxy currently listens on `:3000`. Until the cache is wired into it (see below), it
forwards everything straight to a single backend.

`scratch/scratch-api.py` is a tiny test backend with `/`, `/health` and a `/slow` endpoint
that takes 3 s. It's useful for watching held requests and cold starts.

## Usage

```bash
ram-cacher add                  # register a service: asks for anything you don't pass as a flag
ram-cacher add --unit memos --port 5230 --proxyp 15230 --ram 150
ram-cacher list                 # registered services: running or stopped, memory, requests, cold starts
ram-cacher remove memos         # unregister (doesn't stop it)
ram-cacher run                  # start the proxies and the memory watcher
```

- `--port` is where the service itself listens, and `--proxyp` is the port RAM Cacher listens
  on for it. Point clients at `--proxyp`.
- `--ram` is a first estimate in MiB. It keeps the memory budget safe until the watcher has
  measured the service, and the measurements replace it.
- `add` and `remove` refuse to run while `ram-cacher run` is up. Stop it, make the change,
  then start it again.

## Project layout

```
main.go                          reverse proxy entry point
internal/cache/cache.go          hit/miss handling, eviction loop, probing, starting services
internal/cache/policy.go         GDSF / FaasCache eviction policy
internal/cache/servicefinder.go  services.json, systemd queries, recording cold starts
internal/cache/memchecker.go     available memory from /proc/meminfo
services.json                    registered services
scratch/scratch-api.py           test backend
```

## Roadmap

- [x] Probe, start and stop services through systemd's D-Bus API
- [x] Live per-service memory use from systemd
- [x] Measure cold-start time and frequency for each service, stored in `services.json`
- [x] GDSF / FaasCache eviction policy
- [ ] Wire the cache into the reverse proxy, routing each request to its service
- [ ] Protect services that are in the middle of a request from eviction
- [x] Manage system units (user units aren't supported)
- [ ] Better estimates of how much memory a service needs *before* it starts
- [ ] A configurable cold-start timeout for slow starters, such as Java apps
- [ ] Handle several cache misses at once competing for the same freed memory
- [x] A CLI for registering services and checking the cache's state
- [ ] Tests

## License

[MIT](LICENSE)
