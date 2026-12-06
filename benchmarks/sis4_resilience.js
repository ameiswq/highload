// SIS #4 resilience test: constant SIS #1 peak load for 3 minutes.
// While it runs, stop Redis or Kafka (see INSTRUCTIONS) and check that the API keeps working.
// Run:  k6 run --summary-export=benchmarks/results/sis4-resilience.json benchmarks/sis4_resilience.js

import http from 'k6/http';
import { check } from 'k6';
import exec from 'k6/execution';

const BASE_URL = __ENV.BASE_URL || 'http://localhost:30080';
const USER_OFFSET = Number(__ENV.USER_OFFSET || 300000); // users the load test does not use

export const options = {
    scenarios: {
        votes: { executor: 'constant-arrival-rate', exec: 'vote', rate: 120, timeUnit: '1s', duration: '3m', preAllocatedVUs: 50, maxVUs: 300 },
        reads: { executor: 'constant-arrival-rate', exec: 'readResults', rate: 250, timeUnit: '1s', duration: '3m', preAllocatedVUs: 50, maxVUs: 300 },
    },
    summaryTrendStats: ['avg', 'med', 'p(95)', 'p(99)', 'max'],
};

function uuid() {
    return 'xxxxxxxx-xxxx-4xxx-yxxx-xxxxxxxxxxxx'.replace(/[xy]/g, c => {
        const r = Math.random() * 16 | 0;
        return (c === 'x' ? r : (r & 0x3 | 0x8)).toString(16);
    });
}

export function vote() {
    const userId = 1 + ((USER_OFFSET + exec.scenario.iterationInTest) % 500000);
    const pollId = 1 + Math.floor(Math.random() * 100);
    const optionId = (pollId - 1) * 4 + 1 + Math.floor(Math.random() * 4);
    const res = http.post(
        `${BASE_URL}/v1/polls/${pollId}/votes`,
        JSON.stringify({ user_id: userId, option_id: optionId }),
        { headers: { 'Content-Type': 'application/json', 'Idempotency-Key': uuid() } },
    );
    check(res, { 'vote 201': r => r.status === 201 });
}

export function readResults() {
    const pollId = 1 + Math.floor(Math.random() * 100);
    const res = http.get(`${BASE_URL}/v1/polls/${pollId}/results`);
    check(res, { 'results 200': r => r.status === 200 });
}
