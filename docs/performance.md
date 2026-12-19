# Performance and scaling

## Load test (measured)

Setup: one small machine with **2 vCPUs and 7 GB RAM** running the API, PostgreSQL 16 + PostGIS
**and** the load generator at the same time. 3,000 users and 2,000 open posts spread over ~25 km of
Bengaluru (about 120 posts within 3 km of each user, a dense city). Each request is either a full
feed refresh (90%) or an offer (10%, which also triggers realtime fan-out to everyone within 3 km).

```
go run ./cmd/loadtest -db $DATABASE_URL -url http://localhost:8081 -users 3000 -posts 2000 -c <clients> -d 30s
# The tool deletes test users, so it refuses any database that is not on this machine (localhost) unless you
# pass -allow-remote-db. Never point it at production.
```

| Concurrent clients | Requests/s | p50 | p95 | p99 | Errors |
|---|---|---|---|---|---|
| 10 | 263 | 36 ms | 67 ms | 83 ms | 0 |
| 50 | 249 | 194 ms | 309 ms | 395 ms | 0 |
| 150 | 284 | 508 ms | 879 ms | 1.07 s | 0 |

Throughput levels off at about 250–280 requests/second because the three programs share two CPUs;
past that, requests queue (latency rises) but nothing fails.

**What that means in users:** a phone with the app open refreshes about once every 45 seconds plus
when something changes. 250 requests/s is roughly **8,000–10,000 people with the app open at the
same moment** on this one tiny machine. Daily users are usually 5–10× the peak concurrent number.

Two changes during testing doubled throughput: the 3 km check uses PostGIS sphere distance
(15× faster than spheroid, accurate to ~0.3%), and hot queries use prepared statements so
PostgreSQL reuses plans.

## How to scale further

The API keeps no state between requests, so you add capacity by running more copies.

| Stage | Setup | Rough capacity |
|---|---|---|
| Start | 1 small VPS / Lightsail (2 vCPU) with Docker Compose | thousands of daily users |
| Growing | 2+ API containers (ECS Fargate) behind an ALB; RDS PostgreSQL (db.t4g.medium); EFS for photos | tens of thousands |
| Large | API autoscaling on CPU; RDS larger instance + read replica for `/feed`; Redis for rate limits; S3 + CloudFront for photos; pgx driver | hundreds of thousands |

Things to change when you get there (none needed for launch):

- **Read replica for feeds:** `/feed` is read-only; point it at a replica connection.
- **Redis:** shared rate limits across instances; optional pub/sub if `LISTEN/NOTIFY` volume grows.
- **pgx driver** instead of `lib/pq` for lower CPU per query.
- **Archive old posts** (closed or done for 90+ days) to keep tables small.
- **Run the load test against your real setup** before launch and after big changes; numbers on your hardware are the only ones that count.
