-- +goose Up
-- When the patient was reminded of the follow-up visit the doctor asked for
-- (sent once, a few days before, if nothing is booked with that doctor yet).
ALTER TABLE prescriptions ADD COLUMN follow_up_reminded_at TIMESTAMPTZ;
CREATE INDEX prescriptions_follow_up_due_idx ON prescriptions (follow_up_date)
    WHERE follow_up_date IS NOT NULL AND follow_up_reminded_at IS NULL AND status = 'issued';

-- +goose Down
DROP INDEX prescriptions_follow_up_due_idx;
ALTER TABLE prescriptions DROP COLUMN follow_up_reminded_at;
