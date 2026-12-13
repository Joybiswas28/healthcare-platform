package prescription

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestFollowUps(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	// Visits made before the prescriptions (the database stamps the real clock).
	backdate := func(id string) {
		t.Helper()
		if _, err := f.pool.Exec(ctx, `UPDATE consultations SET requested_at = $2 WHERE id = $1`, id, fixedNow.Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	backdate(f.consultationID)
	child := exec(t, f.pool, `INSERT INTO family_members (owner_id, name, relation) VALUES ($1, 'Rahim Uddin', 'child') RETURNING id`, f.patientID)
	childVisit := exec(t, f.pool, `INSERT INTO consultations (patient_id, doctor_id, subject, description, fee_tokens, commission_bps, status, family_member_id)
		VALUES ($1, $2, 'Cough', 'Cough for a week', 1, 5000, 'active', $3) RETURNING id`, f.patientID, f.doctorID, child)
	backdate(childVisit)

	own, err := f.store.Issue(ctx, f.doctorID, validInput(f.consultationID)) // follow-up 24 Nov
	if err != nil {
		t.Fatal(err)
	}
	in := validInput(childVisit)
	in.FollowUpDate = "2026-11-25"
	forChild, err := f.store.Issue(ctx, f.doctorID, in)
	if err != nil {
		t.Fatal(err)
	}
	if own.FamilyMemberID != nil || forChild.FamilyMemberID == nil || *forChild.FamilyMemberID != child || forChild.FollowUpBooked {
		t.Fatalf("prescriptions: %+v / %+v", own, forChild)
	}
	noFollowUp := validInput(f.consultationID)
	noFollowUp.FollowUpDate = ""
	if _, err := f.store.Issue(ctx, f.doctorID, noFollowUp); err != nil {
		t.Fatal(err)
	}

	list, err := f.store.FollowUps(ctx, f.patientID)
	if err != nil || len(list) != 2 || list[0].ID != own.ID || list[1].ID != forChild.ID {
		t.Fatalf("follow-ups: %+v, %v", list, err)
	}

	at := func(day, hour int) {
		f.store.now = func() time.Time { return time.Date(2026, 11, day, hour, 0, 0, 0, Dhaka) }
	}
	send := func(want int, when string) {
		t.Helper()
		if n, err := f.store.SendFollowUpReminders(ctx); err != nil || n != want {
			t.Fatalf("%s: sent %d (%v), want %d", when, n, err, want)
		}
	}
	reminders := func() []string {
		t.Helper()
		rows, err := f.pool.Query(ctx, `SELECT body FROM notifications
			WHERE user_id = $1 AND kind = 'follow_up_reminder' AND sms_status = 'pending' ORDER BY id`, f.patientID)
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

	at(20, 10)
	send(0, "four days before")
	at(21, 8)
	send(0, "before 9 AM")
	at(21, 9)
	send(1, "three days before the 24th")
	send(0, "again")
	if got := reminders(); len(got) != 1 || !strings.HasPrefix(got[0], "Dr Ayesha Siddiqua asked to see Karim Uddin again on Tue, 24 Nov.") {
		t.Fatalf("reminders = %q", got)
	}

	// A serial booked for the account holder covers their follow-up only.
	a := f.appointment(t, "2026-11-24", "confirmed", 1)
	if list, _ = f.store.FollowUps(ctx, f.patientID); !list[0].FollowUpBooked || list[1].FollowUpBooked {
		t.Fatalf("after booking: %v / %v", list[0].FollowUpBooked, list[1].FollowUpBooked)
	}
	// A cancelled booking doesn't count.
	if _, err := f.pool.Exec(ctx, `UPDATE appointments SET status = 'cancelled' WHERE id = $1`, a); err != nil {
		t.Fatal(err)
	}
	if list, _ = f.store.FollowUps(ctx, f.patientID); list[0].FollowUpBooked {
		t.Fatal("a cancelled booking counted as the follow-up")
	}

	// The child's follow-up is reminded the day it comes within three days,
	// unless an online consultation for the child was opened since.
	at(24, 9)
	if _, err := f.pool.Exec(ctx, `UPDATE consultations SET status = 'completed' WHERE id = $1`, childVisit); err != nil {
		t.Fatal(err)
	}
	followUp := exec(t, f.pool, `INSERT INTO consultations (patient_id, doctor_id, subject, description, fee_tokens, commission_bps, status, family_member_id)
		VALUES ($1, $2, 'Follow-up', 'Still coughing', 1, 5000, 'requested', $3) RETURNING id`, f.patientID, f.doctorID, child)
	send(0, "child's follow-up already requested online")
	if _, err := f.pool.Exec(ctx, `UPDATE consultations SET status = 'rejected' WHERE id = $1`, followUp); err != nil {
		t.Fatal(err)
	}
	send(1, "child's follow-up after the doctor turned the request down")
	if got := reminders(); len(got) != 2 || !strings.Contains(got[1], "Rahim Uddin again tomorrow") {
		t.Fatalf("child's reminder = %q", got)
	}

	// Revoked prescriptions and old follow-ups drop off the list.
	if _, err := f.store.Revoke(ctx, f.doctorID, forChild.ID, "Wrong dose written"); err != nil {
		t.Fatal(err)
	}
	at(30, 9) // the 24th is still within a week
	if list, _ = f.store.FollowUps(ctx, f.patientID); len(list) != 1 || list[0].ID != own.ID {
		t.Fatalf("list on the 30th: %+v", list)
	}
	f.store.now = func() time.Time { return time.Date(2026, 12, 2, 9, 0, 0, 0, Dhaka) }
	if list, _ = f.store.FollowUps(ctx, f.patientID); len(list) != 0 {
		t.Fatalf("list in December: %+v", list)
	}
}
