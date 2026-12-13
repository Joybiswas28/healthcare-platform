-- +goose Up
-- Health tracking: blood pressure, blood sugar, weight and pulse that patients
-- log for themself or a family member. The log is private until the patient
-- shares it with the doctor of an appointment or a consultation for that
-- person (vitals_shared_at).
CREATE TABLE vital_readings (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    owner_id         UUID          NOT NULL REFERENCES users (id),
    family_member_id UUID REFERENCES family_members (id),
    kind             TEXT          NOT NULL CHECK (kind IN ('bp', 'sugar', 'weight', 'pulse')),
    -- bp: systolic and diastolic (mmHg); sugar: mmol/L; weight: kg; pulse: beats a minute
    value            NUMERIC(5, 1) NOT NULL,
    value2           NUMERIC(5, 1),
    sugar_context    TEXT CHECK (sugar_context IN ('fasting', 'after_meal', 'random')),
    measured_at      TIMESTAMPTZ   NOT NULL,
    note             TEXT,
    created_at       TIMESTAMPTZ   NOT NULL DEFAULT now(),
    CHECK ((kind = 'bp') = (value2 IS NOT NULL)),
    CHECK ((kind = 'sugar') = (sugar_context IS NOT NULL))
);

CREATE INDEX vital_readings_person_idx
    ON vital_readings (owner_id, COALESCE(family_member_id, '00000000-0000-0000-0000-000000000000'), measured_at DESC);

ALTER TABLE appointments ADD COLUMN vitals_shared_at TIMESTAMPTZ;
ALTER TABLE consultations ADD COLUMN vitals_shared_at TIMESTAMPTZ;

-- +goose Down
ALTER TABLE consultations DROP COLUMN vitals_shared_at;
ALTER TABLE appointments DROP COLUMN vitals_shared_at;
DROP TABLE vital_readings;
