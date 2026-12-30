# RAM Cacher

**Run more self-hosted services than your RAM can hold.**

**Current version:** [v0.1.0-alpha.1](https://github.com/SaatvikK/ram-cacher/releases/tag/v0.1.0-alpha.1) (pre-release)

RAM Cacher sits in front of your self-hosted services and keeps them running only when they're being used. When a request comes in for a service that's *not* running, it frees up memory by stopping the services least worth keeping, starts the one that was requested, and then lets the request through. From the client's side, the request just takes a moment longer.

It treats your server's RAM like a cache: services are the cached objects, and a request
for a stopped service is a cache miss.

> **Status: alpha.** The whole pipeline works end to end: proxy, eviction, cold starts, memory
> measurement and logging. So far it has only been tested with test backends and synthetic
> traffic, not real apps. Docker-based services aren't supported yet. Grab the
> [latest pre-release](https://github.com/SaatvikK/ram-cacher/releases), and see
> [Roadmap](#roadmap) for what's next.

---

## Why

Lots of people self-host on small, low-RAM VPS instances. RAM Cacher is useful for those who:

- **Want a lot of services at once:** A web UI, a PDF tool, notes, bots, monitoring, etc.
- **Run services that are heavy when being used, but often run idly:** When a service actually does work, it can use much more than it does sitting idle.

Paying for a bigger instance to cover peaks that last a few seconds is wasteful, and they're
often unpredictable anyway. Most of those services sit idle most of the time anyway,
so there's no need to keep them all in memory at once.

## How it works

<!--![Block diagram: client → reverse proxy → service, with the cache path off the proxy](diagrams/block-diagram.png) -->

Each registered service gets its own proxy port. Every request goes through RAM Cacher:

1. **Probe.** RAM Cacher checks whether the service is answering on its port.
   - **Hit:** it's running, so the request goes straight through.
   - **Miss:** it isn't running, so the request is held while the next steps run.
2. **Make room.** It compares how much memory the service needs (`mem_r`, see
   [Configuration](#configuration)) with how much is available (`MemAvailable` from
   `/proc/meminfo`). If there isn't enough, it asks the eviction policy which running service to
   stop, stops it through systemd, and repeats until there's enough room.
3. **Start.** It starts the service's systemd unit and waits for its port to answer, timing how
   long the cold start took.
4. **Release.** The held request goes through to the newly started service.

Misses are handled one at a time, so two services starting at once can't both count on the same
free memory. Everything goes through systemd's D-Bus API. Each service's live memory figure comes
from its unit's `MemoryCurrent`, which covers every process in the unit, and stopping a unit takes
all of its processes down with it.

In the background, a small watcher measures each running service's memory every 30 seconds
and keeps `mem_r` up to date as the average of its recent samples.

## The eviction policy

RAM Cacher evicts using **Greedy-Dual-Size-Frequency** (GDSF), applied to services the way
[FaasCache](https://homes.luddy.indiana.edu/prateeks/papers/faascache-asplos21.pdf)
(Fuerst & Sharma, ASPLOS 2021) applies it to keeping serverless functions warm. Each running
service $i$ gets a priority:

$$P_i = \text{CLK} + \frac{F_i \cdot C_i}{S_i}$$

| Term | Meaning | Where it comes from |
| --- | --- | --- |
| $F_i$ | Frequency | The number of requests the service has had through RAM Cacher |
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
- **A service in the middle of answering a request is never evicted.** It's skipped until its
  requests have finished.
- **A service whose memory use systemd can't report is never evicted.** RAM Cacher won't stop
  something when it can't tell how much memory that would free.

Further reading: Cherkasova, *Improving WWW Proxies Performance with Greedy-Dual-Size-Frequency
Caching Policy* (HP Labs HPL-98-69, 1998); Cao & Irani, *Cost-Aware WWW Proxy Caching
Algorithms* (USITS 1997).

## Requirements

- Linux with systemd. RAM Cacher manages **system units** (`systemctl start/stop`, not
  `--user`). Reading their state needs no special rights, but starting and stopping them needs
  **root**, or a polkit rule that lets your user manage units.
- Memory accounting turned on, so systemd can report each unit's memory use. This is the
  default on modern distros that use cgroup v2.
- `bash`, `jq` and `ss` (from iproute2) for the memory watcher.
- Go 1.26 or later, only if you build from source.

## Install

1. Download the archive for your machine from the
   [releases page](https://github.com/SaatvikK/ram-cacher/releases): `linux-amd64` for most
   VPSes, `linux-arm64` for ARM servers and Raspberry Pis. `SHA256SUMS` is there too, if you
   want to check the download with `sha256sum -c SHA256SUMS --ignore-missing`.
2. Extract it into its own folder:

   ```bash
   mkdir ram-cacher && tar -xzf ram-cacher-*-linux-*.tar.gz -C ram-cacher && cd ram-cacher
   ```

The folder now holds the `ram-cacher` binary, `mem-watcher.sh`, this README and the license.
Keep `mem-watcher.sh` next to the binary: `run` looks for it there. `services.json` and `logs/`
will be created in the same folder.

### Building from source

```bash
git clone https://github.com/SaatvikK/ram-cacher.git
cd ram-cacher
go build -o ram-cacher .
```

This builds `ram-cacher` in the project folder, next to `mem-watcher.sh`.

## Usage

**1. Register your services**, one at a time:

```bash
sudo ./ram-cacher add --unit <UNIT> --port <REAL PORT> --proxyp <PROXY PORT> --ram <EST. RAM IN MiB>
```

For example, `sudo ./ram-cacher add --unit memos --port 5230 --proxyp 15230 --ram 150`. Leave
flags out and it asks for them instead.

| Flag | Meaning |
| --- | --- |
| `--unit` | The systemd unit (`.service` is added if you leave it off) |
| `--port` | The port the service itself listens on |
| `--proxyp` | The port RAM Cacher listens on for it. **Point clients (or your Caddy/nginx config) here.** |
| `--ram` | A first estimate of its RAM use, in whole MiB. The watcher measures the real figure and replaces it. |
| `--name`, `--description` | Optional labels |

**2. Check them:** `sudo ./ram-cacher list` shows each service's state, memory, request count
and average cold start.

**3. Start RAM Cacher:** `sudo ./ram-cacher run`. Stop it with Ctrl-C.

**To unregister a service:** `sudo ./ram-cacher remove <UNIT>`. It isn't stopped, just left alone.

Notes:
- **`add` and `remove` refuse to run while `run` is up.** Stop it, make the change, then start
  it again.
- **Run every command as the same user.** If you use `sudo` for `run`, use it for `add` and
  `remove` too, otherwise they can't write the files `run` created.
- **Proxy ports listen on all interfaces.** Firewall them the way you would the services
  themselves.

### Running at boot

Put RAM Cacher in its own systemd unit, e.g. `/etc/systemd/system/ram-cacher.service` (change
the path to where you extracted it):

```ini
[Unit]
Description=RAM Cacher
After=network.target

[Service]
ExecStart=/opt/ram-cacher/ram-cacher run
Restart=on-failure

[Install]
WantedBy=multi-user.target
```

Then `sudo systemctl daemon-reload && sudo systemctl enable --now ram-cacher`. Don't register
`ram-cacher.service` itself with `add`.

### Logs

`run` writes a log file per day to `logs/YYYY-MM-DD.log` next to `services.json`, as well as to
the terminal. Every line is tagged with where it came from, and each request gets an ID
(`r1`, `r2`, …) that appears on all of its lines:

| Tag | What it logs |
| --- | --- |
| `[proxy]` | each request and its response (status, total time) |
| `[cacher]` | hit or miss, the memory decision, cold-start times |
| `[evict]` | the candidates and their priorities, what was skipped and why, what was stopped |
| `[memory]` | available RAM and what each running service uses, every 30 seconds |
| `[watcher]` | each memory sample and the new `mem_r` |
| `[cli]` | starting and stopping, `add` and `remove` |

So `grep ' r42 ' logs/*.log` shows one request's whole story, and `grep '\[evict\]' logs/*.log`
shows every eviction.

## Configuration

`ram-cacher add` and `remove` manage `services.json`, which is looked up next to the binary
first and then in the current directory. You normally don't need to edit it by hand:

```json
[
  {
    "systemd_name": "memos.service",
    "name": "memos",
    "port": "5230",
    "proxyp": "15230",
    "description": "",
    "fu": 0,
    "cs": [],
    "mem_samples": [],
    "mem_r": 153600
  }
]
```

| Field | Meaning |
| --- | --- |
| `systemd_name` | The service's systemd unit, including `.service` |
| `name`, `description` | Human-readable labels |
| `port` | The local port the service listens on, which RAM Cacher probes and forwards to |
| `proxyp` | The port RAM Cacher listens on for this service |
| `fu` | How many requests it has had through RAM Cacher. **Maintained automatically.** |
| `cs` | Its measured cold-start times in ms. **Maintained automatically.** |
| `mem_samples` | Its recent memory samples in KiB, newest 30 kept. **Maintained by the watcher.** |
| `mem_r` | How much memory it needs, in KiB: your `--ram` estimate at first, then the average of `mem_samples`. **Maintained by the watcher.** |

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
- **No Docker-based services, for now.** If a unit runs `docker run` or `docker compose`, systemd
  only sees the Docker client, not the container, so its memory figures come out far too small.
  Docker support is on the roadmap.

## Project layout

```
main.go                          entry point: hands over to the CLI
internal/cli/                    run, add, remove, list; daily log files
internal/proxy/prox.go           one reverse proxy per service, request IDs and logging
internal/cache/cache.go          hit/miss handling, eviction loop, probing, starting services
internal/cache/policy.go         GDSF / FaasCache eviction policy
internal/cache/inuse.go          tracks requests in flight, so busy services aren't evicted
internal/cache/servicefinder.go  services.json, systemd queries, recording cold starts and requests
internal/cache/memchecker.go     available memory from /proc/meminfo
internal/cache/memlog.go         the periodic [memory] log line
mem-watcher.sh                   samples each running service's memory and updates mem_r
scratch/scratch-api.py           tiny test backend with /, /health and a 3 s /slow endpoint
```

## Roadmap

### v0.1.0-alpha.1 (released)

- [x] Probe, start and stop services through systemd's D-Bus API
- [x] Live per-service memory use from systemd
- [x] Measure cold-start times and request counts for each service, stored in `services.json`
- [x] GDSF / FaasCache eviction policy
- [x] Wire the cache into the reverse proxy, routing each request to its service
- [x] Protect services that are in the middle of a request from eviction
- [x] Manage system units (user units aren't supported)
- [x] Memory estimates before a service starts (from `add`, then measured by the watcher)
- [x] Handle several cache misses at once (one at a time, so they can't compete for the same memory)
- [x] A CLI for registering services and checking the cache's state
- [x] Tagged daily log files

### v0.2.0-alpha.1

- [ ] Docker-based services

### v0.3.0-alpha.1

- [ ] Handle status pages and uptime monitors that check services through the proxy, so their checks don't wake evicted services or count as real use
- [ ] Time limits on every systemd call in the miss path, so a stalled system can't hold up other requests (the start-job wait already has one)
- [ ] Benchmark against plain swap on a memory-tight server

### Later

- [ ] Real-world testing, and tuning the timings and intervals from it
- [ ] A configurable cold-start timeout for slow starters, such as Java apps
- [ ] Wider test coverage

## License

[MIT](LICENSE)
