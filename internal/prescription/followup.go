package prescription

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"

	"healthcare-platform/internal/notify"
)

// Follow-up visits: the doctor writes a follow-up date on the prescription;
// the patient can book it in one step and is reminded a few days before if
// nothing is booked with that doctor yet.

// memberSQL is the family member the prescription is for (NULL for the
// account holder), taken from the visit it was written in.
const memberSQL = `COALESCE(
	(SELECT fa.family_member_id FROM appointments fa WHERE fa.id = p.appointment_id),
	(SELECT fc.family_member_id FROM consultations fc WHERE fc.id = p.consultation_id))`

// followUpBookedSQL: after the prescription, the same person has a serial
// (confirmed or done) or an online consultation (not turned down) with the
// same doctor.
const followUpBookedSQL = `(p.follow_up_date IS NOT NULL AND (
	EXISTS (SELECT 1 FROM appointments na
	        WHERE na.patient_id = p.patient_id AND na.doctor_id = p.doctor_id AND na.created_at > p.issued_at
	          AND na.status IN ('confirmed', 'completed') AND na.family_member_id IS NOT DISTINCT FROM ` + memberSQL + `)
	OR EXISTS (SELECT 1 FROM consultations nc
	        WHERE nc.patient_id = p.patient_id AND nc.doctor_id = p.doctor_id AND nc.requested_at > p.issued_at
	          AND nc.status NOT IN ('rejected', 'cancelled') AND nc.family_member_id IS NOT DISTINCT FROM ` + memberSQL + `)))`

const (
	// FollowUpRemindDays: the reminder goes out from this many days before
	// the follow-up date, from FollowUpRemindHour Dhaka time.
	FollowUpRemindDays = 3
	FollowUpRemindHour = 9
	// A prescription written this recently is not reminded yet: the patient
	// has just seen it.
	followUpQuiet = 12 * time.Hour
	// Follow-ups stay on the patient's list this long after their date.
	followUpListGrace = 7
)

// FollowUps returns the patient's valid prescriptions with a follow-up date
// from a week ago on, soonest first.
func (s *Store) FollowUps(ctx context.Context, patientID string) ([]Prescription, error) {
	since := s.now().In(Dhaka).AddDate(0, 0, -followUpListGrace).Format(time.DateOnly)
	rows, err := s.db.Query(ctx, selectColumns+`
		WHERE p.patient_id = $1 AND p.status = 'issued' AND p.follow_up_date >= $2::date
		ORDER BY p.follow_up_date, p.issued_at`, patientID, since)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Prescription, error) { return scan(r) })
}

// SendFollowUpReminders reminds patients, once per prescription, of a
// follow-up due within FollowUpRemindDays that has nothing booked for it.
func (s *Store) SendFollowUpReminders(ctx context.Context) (int, error) {
	now := s.now().In(Dhaka)
	if now.Hour() < FollowUpRemindHour {
		return 0, nil
	}
	today := now.Format(time.DateOnly)
	until := now.AddDate(0, 0, FollowUpRemindDays).Format(time.DateOnly)

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	rows, err := tx.Query(ctx, `
		SELECT p.id FROM prescriptions p
		WHERE p.status = 'issued' AND p.follow_up_reminded_at IS NULL
		  AND p.follow_up_date BETWEEN $1::date AND $2::date AND p.issued_at < $3
		  AND NOT `+followUpBookedSQL+`
		FOR UPDATE OF p SKIP LOCKED`, today, until, now.Add(-followUpQuiet))
	if err != nil {
		return 0, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(ids) == 0 {
		return 0, err
	}
	if _, err := tx.Exec(ctx, `UPDATE prescriptions SET follow_up_reminded_at = now() WHERE id = ANY($1)`, ids); err != nil {
		return 0, err
	}
	rows, err = tx.Query(ctx, selectColumns+` WHERE p.id = ANY($1)`, ids)
	if err != nil {
		return 0, err
	}
	ps, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Prescription, error) { return scan(r) })
	if err != nil {
		return 0, err
	}
	for _, p := range ps {
		if err := notify.Enqueue(ctx, tx, notify.Msg{
			UserID: p.PatientID,
			Kind:   notify.KindFollowUpReminder,
			Title:  "Follow-up visit",
			Body:   followUpText(p, now),
			SMS:    true,
		}); err != nil {
			return 0, err
		}
	}
	return len(ps), tx.Commit(ctx)
}

func followUpText(p Prescription, now time.Time) string {
	when := "on " + *p.FollowUpDate
	if d, err := time.ParseInLocation(time.DateOnly, *p.FollowUpDate, Dhaka); err == nil {
		switch d.Format(time.DateOnly) {
		case now.Format(time.DateOnly):
			when = "today"
		case now.AddDate(0, 0, 1).Format(time.DateOnly):
			when = "tomorrow"
		default:
			when = "on " + d.Format("Mon, 2 Jan")
		}
	}
	return fmt.Sprintf("%s asked to see %s again %s. Book a serial or an online consultation in the app.",
		p.DoctorName, p.PatientName, when)
}

// RunFollowUpReminders sends due follow-up reminders every few minutes until ctx ends.
func (s *Store) RunFollowUpReminders(ctx context.Context, log *slog.Logger) {
	t := time.NewTicker(5 * time.Minute)
	defer t.Stop()
	for {
		if n, err := s.SendFollowUpReminders(ctx); err != nil && ctx.Err() == nil {
			log.Error("follow-up reminders", "err", err)
		} else if n > 0 {
			log.Info("follow-up reminders sent", "count", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
