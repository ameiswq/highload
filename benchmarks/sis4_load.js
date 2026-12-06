// SIS #4 load test: votes + result reads, load grows step by step until something breaks.
// Run:  k6 run --summary-export=benchmarks/results/sis4-load.json benchmarks/sis4_load.js
//
// Stage 1 = SIS #1 peak (120 votes/s + 250 reads/s), then x3, x6, x10.
// Test data from migrations/001_init.sql: users 1..500000, polls 1..100, 4 options per poll.

import http from 'k6/http';
import { check } from 'k6';
import exec from 'k6/execution';

const BASE_URL = __ENV.BASE_URL || 'http://localhost:30080';

export const options = {
    scenarios: {
        votes: {
            executor: 'ramping-arrival-rate',
            exec: 'vote',
            startRate: 10,
            timeUnit: '1s',
            preAllocatedVUs: 100,
            maxVUs: 1000,
            stages: [
                { target: 120, duration: '30s' },  { target: 120, duration: '1m' },   // SIS #1 peak
                { target: 360, duration: '30s' },  { target: 360, duration: '1m' },   // x3
                { target: 720, duration: '30s' },  { target: 720, duration: '1m' },   // x6
                { target: 1200, duration: '30s' }, { target: 1200, duration: '1m' },  // x10
            ],
        },
        reads: {
            executor: 'ramping-arrival-rate',
            exec: 'readResults',
            startRate: 20,
            timeUnit: '1s',
            preAllocatedVUs: 100,
            maxVUs: 1000,
            stages: [
                { target: 250, duration: '30s' },  { target: 250, duration: '1m' },
                { target: 750, duration: '30s' },  { target: 750, duration: '1m' },
                { target: 1500, duration: '30s' }, { target: 1500, duration: '1m' },
                { target: 2500, duration: '30s' }, { target: 2500, duration: '1m' },
            ],
        },
    },
    // SIS #1 targets: vote p99 < 300 ms, results p99 < 200 ms
    // The per-stage lines make k6 print p95/p99 and errors for every stage separately.
    thresholds: {
        'http_req_duration{scenario:votes}': ['p(99)<300'],
        'http_req_duration{scenario:reads}': ['p(99)<200'],
        'http_req_failed': ['rate<0.01'],
        'http_req_duration{scenario:votes,stage:1}': ['p(99)<300'],
        'http_req_duration{scenario:votes,stage:2}': ['p(99)<300'],
        'http_req_duration{scenario:votes,stage:3}': ['p(99)<300'],
        'http_req_duration{scenario:votes,stage:4}': ['p(99)<300'],
        'http_req_duration{scenario:reads,stage:1}': ['p(99)<200'],
        'http_req_duration{scenario:reads,stage:2}': ['p(99)<200'],
        'http_req_duration{scenario:reads,stage:3}': ['p(99)<200'],
        'http_req_duration{scenario:reads,stage:4}': ['p(99)<200'],
        'http_req_failed{stage:1}': ['rate<0.01'],
        'http_req_failed{stage:2}': ['rate<0.01'],
        'http_req_failed{stage:3}': ['rate<0.01'],
        'http_req_failed{stage:4}': ['rate<0.01'],
    },
    summaryTrendStats: ['avg', 'med', 'p(95)', 'p(99)', 'max'],
};

// every stage is 1.5 minutes (30 s ramp + 1 min hold): 1 = SIS #1 peak, 2 = x3, 3 = x6, 4 = x10
function stage() {
    const seconds = exec.instance.currentTestRunDuration / 1000;
    return String(Math.min(4, 1 + Math.floor(seconds / 90)));
}

function uuid() {
    return 'xxxxxxxx-xxxx-4xxx-yxxx-xxxxxxxxxxxx'.replace(/[xy]/g, c => {
        const r = Math.random() * 16 | 0;
        return (c === 'x' ? r : (r & 0x3 | 0x8)).toString(16);
    });
}

export function vote() {
    // every iteration = a new user, so no "already voted" errors
    const userId = 1 + (exec.scenario.iterationInTest % 500000);
    const pollId = 1 + Math.floor(Math.random() * 100);
    const optionId = (pollId - 1) * 4 + 1 + Math.floor(Math.random() * 4);

    const res = http.post(
        `${BASE_URL}/v1/polls/${pollId}/votes`,
        JSON.stringify({ user_id: userId, option_id: optionId }),
        {
            headers: { 'Content-Type': 'application/json', 'Idempotency-Key': uuid() },
            tags: { stage: stage() },
        },
    );
    check(res, { 'vote 201': r => r.status === 201 });
}

export function readResults() {
    const pollId = 1 + Math.floor(Math.random() * 100);
    const res = http.get(`${BASE_URL}/v1/polls/${pollId}/results`, { tags: { stage: stage() } });
    check(res, { 'results 200': r => r.status === 200 });
}
