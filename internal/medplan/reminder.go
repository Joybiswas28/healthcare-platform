package medplan

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"healthcare-platform/internal/notify"
)

// remindWindow: a time of day is reminded during the hour after it. A reminder
// missed for longer (the server was down) is skipped rather than sent late.
const remindWindow = time.Hour

var slotTitle = map[string]string{"morning": "Morning", "noon": "Noon", "night": "Night"}

// SendReminders reminds patients of the doses due at a time of day that has
// just come, once per plan, day and time of day. Doses already ticked off are
// left out; if all are, nothing is sent.
func (s *Store) SendReminders(ctx context.Context) (int, error) {
	now := s.now().In(Dhaka)
	today := now.Format(time.DateOnly)
	from := now.Add(-remindWindow)
	if from.Day() != now.Day() {
		from = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, Dhaka)
	}
	hi, lo := now.Format("15:04:05"), from.Format("15:04:05")

	rows, err := s.db.Query(ctx, `
		SELECT mp.id, mp.patient_id FROM medicine_plans mp
		JOIN prescriptions rx ON rx.id = mp.prescription_id
		WHERE mp.stopped_at IS NULL AND rx.status = 'issued' AND mp.start_date <= $1::date
		  AND ((mp.morning_time > $2::time AND mp.morning_time <= $3::time)
		    OR (mp.noon_time > $2::time AND mp.noon_time <= $3::time)
		    OR (mp.night_time > $2::time AND mp.night_time <= $3::time))`, today, lo, hi)
	if err != nil {
		return 0, err
	}
	type due struct{ planID, patientID string }
	candidates, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (due, error) {
		var d due
		err := r.Scan(&d.planID, &d.patientID)
		return d, err
	})
	if err != nil {
		return 0, err
	}

	sent := 0
	for _, c := range candidates {
		n, err := s.remindPlan(ctx, c.planID, c.patientID, today, lo, hi)
		sent += n
		if err != nil {
			return sent, err
		}
	}
	return sent, nil
}

func (s *Store) remindPlan(ctx context.Context, planID, patientID, today, lo, hi string) (int, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	ps, err := s.load(ctx, tx, `mp.id = $1`, planID)
	if err != nil || len(ps) == 0 {
		return 0, err
	}
	p := ps[0]
	sent := 0
	for _, sd := range p.Today {
		t := sd.Time + ":00"
		if !(t > lo && t <= hi) {
			continue
		}
		var parts []string
		for _, d := range sd.Doses {
			if !d.Taken {
				parts = append(parts, fmt.Sprintf("%s (%s)", strings.TrimSpace(d.Name+" "+d.Strength), d.Amount))
			}
		}
		if len(parts) == 0 {
			continue
		}
		// Claim this reminder; another server may have sent it already.
		tag, err := tx.Exec(ctx, `
			INSERT INTO medicine_reminders_sent (plan_id, remind_date, slot) VALUES ($1, $2::date, $3)
			ON CONFLICT DO NOTHING`, planID, today, sd.Slot)
		if err != nil {
			return 0, err
		}
		if tag.RowsAffected() == 0 {
			continue
		}
		if err := notify.Enqueue(ctx, tx, notify.Msg{
			UserID: patientID,
			Kind:   notify.KindMedicineReminder,
			Title:  "Medicine time",
			Body: fmt.Sprintf("%s medicines for %s: %s. Tick them off in the app once taken.",
				slotTitle[sd.Slot], p.ForName, strings.Join(parts, ", ")),
			SMS: p.SMS,
		}); err != nil {
			return 0, err
		}
		sent++
	}
	return sent, tx.Commit(ctx)
}

// RunReminders sends due medicine reminders every minute until ctx ends.
func (s *Store) RunReminders(ctx context.Context, log *slog.Logger) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		if n, err := s.SendReminders(ctx); err != nil && ctx.Err() == nil {
			log.Error("medicine reminders", "err", err)
		} else if n > 0 {
			log.Info("medicine reminders sent", "count", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
