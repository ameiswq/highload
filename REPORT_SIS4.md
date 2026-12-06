# SIS #4 — Scale-out and resilience (Polls & Voting)

## 1. What was added

| Requirement | Implementation |
|---|---|
| Caching | Redis, cache-aside for `GET /v1/polls/{id}/results`, TTL 2 s (SIS #1: results update within 2 s) |
| Async processing | After a vote the API publishes an event to Kafka topic `votes` (key = poll id). A worker reads the events and deletes the cached results of that poll |
| Resilience | timeouts (Redis 100 ms, Kafka 1 s), circuit breaker for Redis and Kafka, fallback (Redis down → read from DB, Kafka down → vote still accepted), retries with idempotency key (SIS #2), graceful shutdown, health probes |
| Kubernetes + HPA | Docker image, Deployments for API, worker, PostgreSQL, Redis, Kafka (`k8s/`); HPA: 2–6 API pods, target 50 % CPU |
| Load test | k6, 4 stages: SIS #1 peak (120 votes/s + 250 reads/s), ×3, ×6, ×10 (`benchmarks/sis4_load.js`) |

```
k6 → polls-api (2–6 pods, HPA) → PostgreSQL
                               → Redis (results cache)
                               → Kafka "votes" → worker → Redis (delete cached results)
```

Known weakness: the vote is written to PostgreSQL and then to Kafka (dual write). If Kafka is down, the event is lost (the vote itself is safe). The fix is a transactional outbox (lecture 9).

## 2. Load test results

Setup: Docker Desktop Kubernetes on one laptop, k6 on the same laptop. API pod: 250m CPU request, 500m limit.

| Stage | Target (votes + reads /s) | Done /s | Vote p95 / p99 | Read p95 / p99 | Errors | API pods |
|---|---|--:|--:|--:|--:|--:|
| 1 (SIS #1 peak) | 120 + 250 | 313 | 75 ms / 254 ms | 26 ms / 99 ms | **0 %** | 2 |
| 2 (×3) | 360 + 750 | 940 | 3.16 s / 4.35 s | 2.05 s / 2.13 s | 13.1 % | 2 → 6 |
| 3 (×6) | 720 + 1500 | 1 059 | 3.41 s / 3.91 s | 2.07 s / 2.14 s | 42.8 % | 6 |
| 4 (×10) | 1200 + 2500 | 1 037 | 3.27 s / 3.64 s | 2.06 s / 2.10 s | 46.7 % | 6 |

* At the SIS #1 peak the SLOs are met (vote p99 < 300 ms, results p99 < 200 ms, no errors).
* Above that, throughput stops at ≈ 1 000 requests/s. All errors are result reads that hit the 2 s handler timeout (504); all votes succeeded but slowly.
* **HPA:** CPU reached 145 % of the request at the end of stage 1; pods went 2 → 4 after ≈ 30 s and to the maximum of 6 after ≈ 1.5 min.

## 3. Resilience test

Constant SIS #1 peak load for 3 min; Redis and then Kafka were stopped and started again (`kubectl scale ... --replicas=0/1`).

Result: **0 errors out of 66 523 requests**, p99 291 ms.
* Redis down: reads go to PostgreSQL, only short latency spikes.
* Kafka down: votes still return `201`. Every ≈ 12 s there is a short spike: the circuit breaker stays open for 10 s, then tries Kafka again, waits for the 1 s timeout and opens again.

## 4. Bottleneck analysis

**The bottleneck is PostgreSQL.**

Evidence:
1. The HPA scaled the API from 2 to 6 pods, but latency did not improve. After scaling, API pods used only 270–350m of their 500m limit.
2. PostgreSQL was the busiest component: its CPU grew from 0.35 to ≈ 1.5 cores and then stopped growing, although the load kept increasing.
3. Throughput stayed at ≈ 1 000 requests/s from stage 2 to stage 4.

Reasons:
* Every vote is a transaction that locks the poll row and updates a counter row (`vote_count + 1`). Votes for the same option wait for each other.
* The worker deletes the cached results on every vote. At hundreds of votes per second the cache is almost always empty, so result reads also go to the database.
* Slow transactions hold the pool connections (10 per pod), so other requests wait for a connection until they time out.
* Everything, including k6, runs on one laptop and shares the same CPU.

How to fix:
* Do not delete the cache on every vote: the 2 s TTL is enough for SIS #1. Or update the counters in Redis instead.
* Update the vote counters in the worker in batches instead of inside the vote transaction.
* Add a read replica and PgBouncer (lecture 7) and give PostgreSQL more CPU.

After the database, the next bottleneck would be the API pods (already at `maxReplicas: 6`).

## 5. Limitations
* One laptop for the cluster and k6; each test was run once.
* PostgreSQL, Redis and Kafka are single instances without replication.
* No transactional outbox.
