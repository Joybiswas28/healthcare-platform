-- +goose Up
-- Medicine reminders: a patient turns a prescription into a daily schedule
-- (morning, noon, night) and is reminded when it is time, and ticks off each
-- dose they take.
CREATE TABLE medicine_plans (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    patient_id      UUID        NOT NULL REFERENCES users (id),
    prescription_id UUID        NOT NULL REFERENCES prescriptions (id),
    start_date      DATE        NOT NULL,
    morning_time    TIME        NOT NULL,
    noon_time       TIME        NOT NULL,
    night_time      TIME        NOT NULL,
    sms             BOOLEAN     NOT NULL DEFAULT false,
    stopped_at      TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (morning_time < noon_time AND noon_time < night_time)
);
-- One running plan per prescription; saving a new one stops the old.
CREATE UNIQUE INDEX medicine_plans_running_idx ON medicine_plans (prescription_id) WHERE stopped_at IS NULL;
CREATE INDEX medicine_plans_patient_idx ON medicine_plans (patient_id) WHERE stopped_at IS NULL;

-- The medicines of the plan, copied from the prescription. An amount is what
-- to take at that time of day ("1", "½", "2"); empty means none.
CREATE TABLE medicine_plan_items (
    plan_id      UUID     NOT NULL REFERENCES medicine_plans (id) ON DELETE CASCADE,
    idx          INT      NOT NULL CHECK (idx >= 0),
    name         TEXT     NOT NULL,
    strength     TEXT     NOT NULL DEFAULT '',
    form         TEXT     NOT NULL DEFAULT '',
    instructions TEXT     NOT NULL DEFAULT '',
    morning      TEXT     NOT NULL DEFAULT '',
    noon         TEXT     NOT NULL DEFAULT '',
    night        TEXT     NOT NULL DEFAULT '',
    days         INT      NOT NULL CHECK (days BETWEEN 1 AND 365),
    PRIMARY KEY (plan_id, idx),
    CHECK (morning <> '' OR noon <> '' OR night <> '')
);

-- Doses the patient marked as taken.
CREATE TABLE medicine_doses (
    plan_id   UUID        NOT NULL,
    idx       INT         NOT NULL,
    dose_date DATE        NOT NULL,
    slot      TEXT        NOT NULL CHECK (slot IN ('morning', 'noon', 'night')),
    taken_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (plan_id, idx, dose_date, slot),
    FOREIGN KEY (plan_id, idx) REFERENCES medicine_plan_items (plan_id, idx) ON DELETE CASCADE
);

-- Reminders already sent, so each time of day is reminded once.
CREATE TABLE medicine_reminders_sent (
    plan_id     UUID NOT NULL REFERENCES medicine_plans (id) ON DELETE CASCADE,
    remind_date DATE NOT NULL,
    slot        TEXT NOT NULL,
    PRIMARY KEY (plan_id, remind_date, slot)
);

-- +goose Down
DROP TABLE medicine_reminders_sent;
DROP TABLE medicine_doses;
DROP TABLE medicine_plan_items;
DROP TABLE medicine_plans;
