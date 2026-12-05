# project cache

_Placeholder name — the real one hasn't been settled yet._

**Purpose:** a RAM-aware cache layer that keeps self-hosted services resident only while they
are being asked for.

## Problem statement

Plenty of people run their self-hosted services on small VPS boxes — a 2 GB instance is
typical, and a 2 GB box is where this hurts. The RAM is the binding constraint, not CPU:

- many services are wanted at once (web UI, PDF tool, notes, DNS, mail, bots …)
- when one of them actually does real work its peak footprint is far above its idle one —
  asking Stirling to merge two PDFs is enough to take the box down (observed on a 2 GB box:
  the server ran out of RAM and the request died)

Paying for a bigger instance to cover peaks that last seconds is wasteful, and the peaks are
not predictable enough to pre-allocate.

## The idea

Put a small cache layer in front of the services. RAM becomes the cache, services become the
cached objects, and an incoming request becomes a page fault.

The layer sits at the application layer and catches every request aimed at a managed service.
On each request:

1. **Catch** — the request is intercepted instead of reaching the service directly.
2. **Hold** — the layer keeps the request queued and does not pass it on yet.
3. **Probe** — it queries the target service itself. A response means the service is resident
   (cache hit).
   - **hit** → forward the request and let it run as usual.
   - **no response** → the service isn't running; this is a cache **miss**, continue below.
4. **Estimate** — work out, on average, how much RAM this service usually takes.
5. **Evict** — compare that footprint against what is currently free. If room is needed,
   decide how many resident services must go to make room, pick them by the eviction policy,
   and evict them.
6. **Fill** — spin the new service up, then release the held request into it, so from the
   client's side the request simply took a little longer.

## Components

| Piece | Job |
| --- | --- |
| Request interceptor | watches the managed ports, catches requests, holds them while a miss is resolved |
| Liveness probe | asks a service whether it is up, to tell a hit from a miss |
| Footprint estimator | per-service figure for "how much RAM this usually takes" |
| Evictor | decides which resident services to drop and how many are needed |
| Lifecycle manager | starts and stops the services (units/containers) |

## Open questions (not settled in the brief)

- **Interception mechanism** — listen on every port and route, versus an explicit per-service
  port mapping.
- **How the footprint is known** — measured by sampling while running, declared by the service,
  or learned per service over time; peak or steady state.
- **Eviction policy** — nothing chosen yet: least-recently-requested, smallest footprint first,
  longest-idle first, or a mix.
- **Cold-start budget** — how long a held request may wait before the client gives up, and what
  the layer does when a service starts slower than that.
- **Stateful and in-flight services** — evicting a service that is mid-request, or that holds
  state, is a different problem from evicting an idle one.
- **Simultaneous misses** — several misses at once competing for the same freed RAM.
- **Never-evict set** — some services can't be evicted at all (DNS for the box, for example).

## Requirements

- Go 1.26+ (`/usr/local/go/bin/go` on this machine; not on the default PATH)

## Development

```bash
go build ./...
go run .
go test ./...
```

## Status

Scaffolded: Go module `github.com/SaatvikK/project-cache`. Architecture recorded above;
nothing implemented yet.
