package vitals_test

import (
	"context"
	"testing"
	"time"

	"healthcare-platform/internal/appointment"
	"healthcare-platform/internal/doctor"
	"healthcare-platform/internal/family"
	"healthcare-platform/internal/platform/apperr"
	"healthcare-platform/internal/platform/database/dbtest"
	"healthcare-platform/internal/user"
	"healthcare-platform/internal/vitals"
)

func wantKind(t *testing.T, err error, k apperr.Kind, what string) {
	t.Helper()
	if !apperr.Is(err, k) {
		t.Fatalf("%s: got error %v, want kind %d", what, err, k)
	}
}

func f(v float64) *float64 { return &v }

func TestVitals(t *testing.T) {
	pool := dbtest.New(t)
	ctx := context.Background()
	s := vitals.NewStore(pool)
	ds, as, fs := doctor.NewStore(pool), appointment.NewStore(pool), family.NewStore(pool)

	doc := dbtest.CreateUser(t, pool, "Dr One", "01711111111", user.RoleDoctor)
	otherDoc := dbtest.CreateUser(t, pool, "Dr Two", "01722222222", user.RoleDoctor)
	pat := dbtest.CreateUser(t, pool, "Karim", "01811111111", user.RolePatient)
	stranger := dbtest.CreateUser(t, pool, "Stranger", "01822222222", user.RolePatient)
	if _, err := ds.UpdateProfile(ctx, doc, doctor.ProfileInput{BMDCRegNo: "A-12345", Specialization: "Medicine", Degrees: "MBBS"}); err != nil {
		t.Fatal(err)
	}
	if _, err := ds.Verify(ctx, doc, doctor.VerifyInput{Status: doctor.StatusApproved}); err != nil {
		t.Fatal(err)
	}
	ch, err := ds.CreateChamber(ctx, doc, doctor.ChamberInput{Name: "City Chamber", Address: "12 Station Road", District: "Dhaka", FeePaisa: 50000})
	if err != nil {
		t.Fatal(err)
	}
	day := time.Now().In(appointment.Dhaka).AddDate(0, 0, 7)
	sc, err := ds.AddSchedule(ctx, doctor.DoctorScope(doc), ch.ID, doctor.ScheduleInput{Weekday: int(day.Weekday()), StartTime: "17:00", EndTime: "21:00", MaxPatients: 10})
	if err != nil {
		t.Fatal(err)
	}
	appt, err := as.Book(ctx, pat, sc.ID, day.Format(time.DateOnly))
	if err != nil {
		t.Fatal(err)
	}
	child, err := fs.Add(ctx, pat, family.Input{Name: "Rahim", Relation: "child"})
	if err != nil {
		t.Fatal(err)
	}

	// Validation.
	future := time.Now().Add(time.Hour)
	for name, in := range map[string]vitals.Input{
		"bp without diastolic": {Kind: "bp", Value: 120},
		"diastolic too high":   {Kind: "bp", Value: 120, Value2: f(125)},
		"systolic too high":    {Kind: "bp", Value: 300, Value2: f(90)},
		"sugar in mg/dL":       {Kind: "sugar", Value: 110},
		"bad sugar context":    {Kind: "sugar", Value: 6, SugarContext: "lunch"},
		"weight zero":          {Kind: "weight", Value: 0},
		"pulse too low":        {Kind: "pulse", Value: 10},
		"unknown kind":         {Kind: "height", Value: 170},
		"in the future":        {Kind: "weight", Value: 70, MeasuredAt: &future},
	} {
		_, err := s.Add(ctx, pat, in)
		wantKind(t, err, apperr.KindValidation, name)
	}
	_, err = s.Add(ctx, stranger, vitals.Input{Kind: "weight", Value: 70, FamilyMemberID: child.ID})
	wantKind(t, err, apperr.KindNotFound, "someone else's family member")

	add := func(in vitals.Input) vitals.Reading {
		t.Helper()
		r, err := s.Add(ctx, pat, in)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	level := func(r vitals.Reading) string {
		if r.Level == nil {
			return "-"
		}
		return *r.Level
	}
	old := time.Now().AddDate(0, 0, -200)
	bp := add(vitals.Input{Kind: "bp", Value: 150, Value2: f(95), Note: " after walking "})
	fasting := add(vitals.Input{Kind: "sugar", Value: 6.24, SugarContext: "fasting"})
	afterMeal := add(vitals.Input{Kind: "sugar", Value: 12, SugarContext: "after_meal"})
	weight := add(vitals.Input{Kind: "weight", Value: 70.25, Value2: f(1)})
	pulse := add(vitals.Input{Kind: "pulse", Value: 48, MeasuredAt: &old})
	childSugar := add(vitals.Input{Kind: "sugar", Value: 3.5, FamilyMemberID: child.ID})
	switch {
	case level(bp) != "high" || *bp.Value2 != 95 || *bp.Note != "after walking" || bp.SugarContext != nil:
		t.Fatalf("bp = %+v", bp)
	case level(fasting) != "normal" || fasting.Value != 6.2:
		t.Fatalf("fasting = %+v", fasting)
	case level(afterMeal) != "high":
		t.Fatalf("after meal = %+v", afterMeal)
	case level(weight) != "-" || weight.Value != 70.3 || weight.Value2 != nil:
		t.Fatalf("weight = %+v", weight)
	case level(pulse) != "low":
		t.Fatalf("pulse = %+v", pulse)
	case level(childSugar) != "low" || *childSugar.SugarContext != "random" || *childSugar.FamilyMemberID != child.ID:
		t.Fatalf("child's sugar = %+v", childSugar)
	}

	// Lists are per person, newest first.
	list := func(person, kind string, days int) []vitals.Reading {
		t.Helper()
		rs, err := s.List(ctx, pat, person, kind, days)
		if err != nil {
			t.Fatal(err)
		}
		return rs
	}
	if rs := list("self", "", 0); len(rs) != 5 || rs[4].ID != pulse.ID {
		t.Fatalf("own list = %+v", rs)
	}
	if rs := list("", "sugar", 0); len(rs) != 2 {
		t.Fatalf("own sugar = %+v", rs)
	}
	if rs := list("self", "", 30); len(rs) != 4 {
		t.Fatalf("last 30 days = %d readings", len(rs))
	}
	if rs := list(child.ID, "", 0); len(rs) != 1 || rs[0].ID != childSugar.ID {
		t.Fatalf("child's list = %+v", rs)
	}
	_, err = s.List(ctx, pat, "someone", "", 0)
	wantKind(t, err, apperr.KindValidation, "bad person")
	if rs, _ := s.List(ctx, stranger, "self", "", 0); len(rs) != 0 {
		t.Fatalf("stranger sees %d readings", len(rs))
	}

	wantKind(t, s.Delete(ctx, stranger, weight.ID), apperr.KindNotFound, "delete someone else's reading")
	if err := s.Delete(ctx, pat, weight.ID); err != nil {
		t.Fatal(err)
	}

	// The appointment's doctor sees the patient's log only once it is shared,
	// and only the last 180 days of it.
	view := func(userID, what string) vitals.Shared {
		t.Helper()
		v, err := s.ForAppointment(ctx, userID, appt.ID)
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		return v
	}
	if v := view(doc, "doctor before sharing"); v.Shared || len(v.Readings) != 0 || v.PersonName != "Karim" {
		t.Fatalf("doctor before sharing = %+v", v)
	}
	if v := view(pat, "patient"); v.Shared || len(v.Readings) != 3 {
		t.Fatalf("patient's view = %+v", v)
	}
	_, err = s.ForAppointment(ctx, otherDoc, appt.ID)
	wantKind(t, err, apperr.KindNotFound, "another doctor")
	_, err = s.ShareWithAppointment(ctx, stranger, appt.ID, true)
	wantKind(t, err, apperr.KindNotFound, "stranger shares")

	if v, err := s.ShareWithAppointment(ctx, pat, appt.ID, true); err != nil || !v.Shared {
		t.Fatalf("share = %+v, %v", v, err)
	}
	if v := view(doc, "doctor after sharing"); !v.Shared || len(v.Readings) != 3 || v.Readings[0].ID != afterMeal.ID {
		t.Fatalf("doctor after sharing = %+v", v)
	}
	if a, _ := as.ListForDoctor(ctx, doc, appt.Date); len(a) != 1 || !a[0].VitalsShared {
		t.Fatalf("doctor's day list = %+v", a)
	}

	// Cancelled: the doctor no longer sees it, and it can't be shared again,
	// but it can still be unshared.
	if _, err := as.Cancel(ctx, pat, appt.ID); err != nil {
		t.Fatal(err)
	}
	if v := view(doc, "doctor after cancelling"); len(v.Readings) != 0 {
		t.Fatalf("doctor after cancelling = %+v", v)
	}
	if _, err := s.ShareWithAppointment(ctx, pat, appt.ID, false); err != nil {
		t.Fatal(err)
	}
	_, err = s.ShareWithAppointment(ctx, pat, appt.ID, true)
	wantKind(t, err, apperr.KindConflict, "share a cancelled appointment")

	// A consultation for the child: shared while requested, the doctor sees
	// the child's log once they accept.
	var cid string
	if err := pool.QueryRow(ctx, `INSERT INTO consultations (patient_id, doctor_id, subject, description, fee_tokens, commission_bps, family_member_id)
		VALUES ($1, $2, 'Low sugar', 'Feels dizzy', 1, 5000, $3) RETURNING id`, pat, doc, child.ID).Scan(&cid); err != nil {
		t.Fatal(err)
	}
	if v, err := s.ShareWithConsultation(ctx, pat, cid, true); err != nil || !v.Shared || v.PersonName != "Rahim" || len(v.Readings) != 1 {
		t.Fatalf("share consultation = %+v, %v", v, err)
	}
	if v, _ := s.ForConsultation(ctx, doc, cid); len(v.Readings) != 0 {
		t.Fatalf("doctor before accepting = %+v", v)
	}
	if _, err := pool.Exec(ctx, `UPDATE consultations SET status = 'accepted' WHERE id = $1`, cid); err != nil {
		t.Fatal(err)
	}
	if v, _ := s.ForConsultation(ctx, doc, cid); len(v.Readings) != 1 || v.Readings[0].ID != childSugar.ID {
		t.Fatalf("doctor after accepting = %+v", v)
	}
	_, err = s.ForConsultation(ctx, stranger, cid)
	wantKind(t, err, apperr.KindNotFound, "stranger's view of the consultation")
}
