package medplan

import (
	"context"
	"strings"
	"testing"
	"time"

	"healthcare-platform/internal/platform/apperr"
	"healthcare-platform/internal/platform/database/dbtest"
	"healthcare-platform/internal/user"
)

func wantKind(t *testing.T, err error, k apperr.Kind, what string) {
	t.Helper()
	if !apperr.Is(err, k) {
		t.Fatalf("%s: got error %v, want kind %d", what, err, k)
	}
}

func TestMedicinePlan(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.New(t)
	s := NewStore(pool)
	at := func(day, hour, minute int) {
		s.now = func() time.Time { return time.Date(2026, 12, day, hour, minute, 0, 0, Dhaka) }
	}
	at(1, 7, 0)

	patient := dbtest.CreateUser(t, pool, "Karim Uddin", "01811111111", user.RolePatient)
	other := dbtest.CreateUser(t, pool, "Someone", "01822222222", user.RolePatient)
	doc := dbtest.CreateUser(t, pool, "Dr Rahman", "01711111111", user.RoleDoctor)
	var cid, rx string
	if err := pool.QueryRow(ctx, `INSERT INTO consultations (patient_id, doctor_id, subject, description, fee_tokens, commission_bps, status)
		VALUES ($1, $2, 'Fever', 'Fever', 1, 5000, 'completed') RETURNING id`, patient, doc).Scan(&cid); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO prescriptions (code, doctor_id, patient_id, consultation_id, doctor_name, doctor_bmdc, patient_name, medicines)
		VALUES ('RXTEST01', $1, $2, $3, 'Dr Rahman', 'A-1', 'Rahim Uddin',
		'[{"name":"Napa","strength":"500 mg","form":"Tab.","dosage":"1+1+1","duration":"5 days"},
		  {"name":"Fexo","strength":"120 mg","form":"Tab.","dosage":"0+0+1","duration":"7 days"},
		  {"name":"ORS","form":"Sachet","dosage":"as needed","duration":""},
		  {"name":"Zinc syrup","form":"Syrup","dosage":"2 tsp thrice daily","duration":"১০ দিন"}]') RETURNING id`,
		doc, patient, cid).Scan(&rx); err != nil {
		t.Fatal(err)
	}

	// The draft reads what it can from the prescription.
	d, err := s.Draft(ctx, patient, rx)
	if err != nil || len(d.Items) != 4 || d.StartDate != "2026-12-01" || d.Times != DefaultTimes {
		t.Fatalf("draft: %+v, %v", d, err)
	}
	if it := d.Items[0]; !it.Understood || it.Morning != "1" || it.Noon != "1" || it.Night != "1" || it.Days != 5 {
		t.Fatalf("Napa draft = %+v", it)
	}
	if it := d.Items[1]; !it.Understood || it.Morning != "" || it.Night != "1" || it.Days != 7 {
		t.Fatalf("Fexo draft = %+v", it)
	}
	if d.Items[2].Understood || d.Items[3].Understood || d.Items[3].Days != 10 {
		t.Fatalf("free-text dosages: %+v %+v", d.Items[2], d.Items[3])
	}
	_, err = s.Draft(ctx, other, rx)
	wantKind(t, err, apperr.KindNotFound, "someone else's prescription")

	good := func() Input {
		return Input{StartDate: "2026-12-01", Times: DefaultTimes, Items: []ItemInput{
			{Index: 0, Morning: "1", Noon: "1", Night: "1", Days: 5},
			{Index: 1, Night: "1", Days: 7},
		}}
	}
	bad := map[string]func(*Input){
		"no medicines":        func(in *Input) { in.Items = nil },
		"same medicine twice": func(in *Input) { in.Items[1].Index = 0 },
		"no such medicine":    func(in *Input) { in.Items[1].Index = 9 },
		"odd amount":          func(in *Input) { in.Items[0].Noon = "a few" },
		"no time of day":      func(in *Input) { in.Items[1].Night = "0" },
		"no days":             func(in *Input) { in.Items[0].Days = 0 },
		"times out of order":  func(in *Input) { in.Times.Noon = "07:00" },
		"bad time":            func(in *Input) { in.Times.Night = "9 PM" },
		"start long ago":      func(in *Input) { in.StartDate = "2026-11-01" },
	}
	for what, change := range bad {
		in := good()
		change(&in)
		_, err := s.Save(ctx, patient, rx, in)
		wantKind(t, err, apperr.KindValidation, what)
	}
	_, err = s.Save(ctx, other, rx, good())
	wantKind(t, err, apperr.KindNotFound, "plan for someone else's prescription")

	p, err := s.Save(ctx, patient, rx, good())
	if err != nil {
		t.Fatal(err)
	}
	if p.ForName != "Rahim Uddin" || p.EndDate != "2026-12-07" || len(p.Items) != 2 || p.Items[0].EndDate != "2026-12-05" ||
		len(p.Today) != 3 || len(p.Today[2].Doses) != 2 || p.DueSoFar != 0 {
		t.Fatalf("saved plan: %+v", p)
	}

	reminders := func() []string {
		t.Helper()
		rows, err := pool.Query(ctx, `SELECT body FROM notifications
			WHERE user_id = $1 AND kind = 'medicine_reminder' AND sms_status IS NULL ORDER BY id`, patient)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var b string
			if err := rows.Scan(&b); err != nil {
				t.Fatal(err)
			}
			out = append(out, b)
		}
		return out
	}
	send := func(want int, when string) {
		t.Helper()
		if n, err := s.SendReminders(ctx); err != nil || n != want {
			t.Fatalf("%s: sent %d (%v), want %d", when, n, err, want)
		}
	}

	send(0, "before the morning time")
	at(1, 8, 5)
	send(1, "morning")
	send(0, "morning again")
	if got := reminders(); len(got) != 1 || !strings.HasPrefix(got[0], "Morning medicines for Rahim Uddin: Napa 500 mg (1).") {
		t.Fatalf("morning reminder = %q", got)
	}

	// Ticking off doses.
	if p, err = s.MarkDose(ctx, patient, p.ID, 0, "2026-12-01", "morning", true); err != nil || !p.Today[0].Doses[0].Taken ||
		p.DueSoFar != 1 || p.TakenSoFar != 1 {
		t.Fatalf("mark morning: %+v, %v", p, err)
	}
	_, err = s.MarkDose(ctx, patient, p.ID, 1, "2026-12-01", "morning", true)
	wantKind(t, err, apperr.KindValidation, "a dose that isn't scheduled")
	_, err = s.MarkDose(ctx, patient, p.ID, 0, "2026-12-02", "morning", true)
	wantKind(t, err, apperr.KindValidation, "tomorrow's dose")
	_, err = s.MarkDose(ctx, other, p.ID, 0, "2026-12-01", "morning", true)
	wantKind(t, err, apperr.KindNotFound, "someone else's plan")

	// Noon's only dose is taken early: no reminder then.
	at(1, 13, 30)
	if _, err := s.MarkDose(ctx, patient, p.ID, 0, "2026-12-01", "noon", true); err != nil {
		t.Fatal(err)
	}
	at(1, 14, 10)
	send(0, "noon, already taken")
	// A reminder missed by over an hour is not sent late.
	at(1, 15, 30)
	send(0, "long after noon")

	at(1, 21, 0)
	send(1, "night")
	if got := reminders(); len(got) != 2 || !strings.Contains(got[1], "Napa 500 mg (1), Fexo 120 mg (1)") {
		t.Fatalf("night reminder = %q", got)
	}
	if p, err = s.MarkDose(ctx, patient, p.ID, 0, "2026-12-01", "morning", false); err != nil || p.DueSoFar != 4 || p.TakenSoFar != 1 {
		t.Fatalf("untick and count: %+v, %v", p, err)
	}

	// After Napa's 5 days only Fexo is left, at night.
	at(6, 9, 0)
	if ps, err := s.Running(ctx, patient); err != nil || len(ps) != 1 || len(ps[0].Today) != 1 ||
		ps[0].Today[0].Slot != "night" || ps[0].Today[0].Doses[0].Name != "Fexo" {
		t.Fatalf("day 6: %+v, %v", ps, err)
	}

	// Saving again replaces the plan, with SMS this time.
	in := good()
	in.StartDate, in.SMS = "2026-12-06", true
	p2, err := s.Save(ctx, patient, rx, in)
	if err != nil || p2.ID == p.ID || !p2.SMS {
		t.Fatalf("replace: %+v, %v", p2, err)
	}
	if ps, _ := s.Running(ctx, patient); len(ps) != 1 || ps[0].ID != p2.ID {
		t.Fatalf("running after replace: %+v", ps)
	}
	_, err = s.MarkDose(ctx, patient, p.ID, 1, "2026-12-01", "night", true)
	wantKind(t, err, apperr.KindConflict, "a dose of the replaced plan")
	at(6, 8, 1)
	send(1, "morning with SMS")
	var sms int
	pool.QueryRow(ctx, `SELECT count(*) FROM notifications WHERE user_id = $1 AND kind = 'medicine_reminder' AND sms_status = 'pending'`,
		patient).Scan(&sms)
	if sms != 1 {
		t.Fatalf("SMS reminders = %d", sms)
	}

	// Stopping, and a revoked prescription.
	if err := s.Stop(ctx, patient, p2.ID); err != nil {
		t.Fatal(err)
	}
	wantKind(t, s.Stop(ctx, patient, p2.ID), apperr.KindNotFound, "stop twice")
	if ps, _ := s.Running(ctx, patient); len(ps) != 0 {
		t.Fatalf("running after stop: %+v", ps)
	}
	if _, err := pool.Exec(ctx, `UPDATE prescriptions SET status = 'revoked' WHERE id = $1`, rx); err != nil {
		t.Fatal(err)
	}
	_, err = s.Save(ctx, patient, rx, good())
	wantKind(t, err, apperr.KindConflict, "reminders for a revoked prescription")
}
