-- Database schema for the Polls & Voting service.
-- In Kubernetes this file is run once by the postgres container on first start.

CREATE TABLE users (
    id       BIGSERIAL PRIMARY KEY,
    username TEXT NOT NULL UNIQUE
);

CREATE TABLE polls (
    id              BIGSERIAL PRIMARY KEY,
    owner_id        BIGINT NOT NULL REFERENCES users(id),
    question        TEXT NOT NULL,
    status          TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'closed')),
    allow_anonymous BOOLEAN NOT NULL DEFAULT false,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE poll_options (
    id          BIGSERIAL PRIMARY KEY,
    poll_id     BIGINT NOT NULL REFERENCES polls(id) ON DELETE CASCADE,
    option_text TEXT NOT NULL,
    vote_count  INT NOT NULL DEFAULT 0
);

-- one vote per user per poll
CREATE TABLE poll_participations (
    poll_id BIGINT NOT NULL REFERENCES polls(id),
    user_id BIGINT NOT NULL REFERENCES users(id),
    PRIMARY KEY (poll_id, user_id)
);

CREATE TABLE votes (
    id              BIGSERIAL PRIMARY KEY,
    poll_id         BIGINT NOT NULL REFERENCES polls(id),
    user_id         BIGINT NOT NULL REFERENCES users(id),
    option_id       BIGINT NOT NULL REFERENCES poll_options(id),
    idempotency_key UUID NOT NULL UNIQUE,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- index for the results query (WHERE poll_id = ? ORDER BY id), see SIS #3
CREATE INDEX poll_options_poll_id_idx ON poll_options (poll_id, id);

-- test data for the load test:
-- 500 000 users, 100 open polls, 4 options each (option ids of poll p: (p-1)*4+1 .. (p-1)*4+4)
INSERT INTO users (id, username)
SELECT g, 'user' || g FROM generate_series(1, 500000) g;

INSERT INTO polls (id, owner_id, question, allow_anonymous)
SELECT p, 1, 'Test poll ' || p || '?', true FROM generate_series(1, 100) p;

INSERT INTO poll_options (id, poll_id, option_text)
SELECT (p - 1) * 4 + o, p, 'Option ' || o
FROM generate_series(1, 100) p CROSS JOIN generate_series(1, 4) o;

SELECT setval('users_id_seq', 500000);
SELECT setval('polls_id_seq', 100);
SELECT setval('poll_options_id_seq', 400);
