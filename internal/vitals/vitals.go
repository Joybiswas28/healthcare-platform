// Package vitals is a patient's health log: blood pressure, blood sugar,
// weight and pulse, for themself and their family members. The patient can
// share the log of the person a visit is for with the doctor of that
// appointment or consultation.
package vitals

import (
	"context"
	"errors"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"healthcare-platform/internal/family"
	"healthcare-platform/internal/platform/apperr"
)

const (
	// MaxReadings caps how many readings one account keeps.
	MaxReadings = 5000
	// SharedDays is how far back a doctor sees a shared log.
	SharedDays = 180
	// MaxDays is the longest period the patient's own list covers.
	MaxDays = 730
)

type Reading struct {
	ID             string    `json:"id"`
	FamilyMemberID *string   `json:"family_member_id"` // null: the account holder
	Kind           string    `json:"kind"`             // bp, sugar, weight, pulse
	Value          float64   `json:"value"`            // bp: systolic; sugar: mmol/L; weight: kg; pulse: per minute
	Value2         *float64  `json:"value2"`           // bp: diastolic
	SugarContext   *string   `json:"sugar_context"`    // sugar: fasting, after_meal, random
	MeasuredAt     time.Time `json:"measured_at"`
	Note           *string   `json:"note"`
	// Level is a rough guide (low, normal, high); null for weight.
	Level *string `json:"level"`
}

type Input struct {
	FamilyMemberID string     `json:"family_member_id"`
	Kind           string     `json:"kind"`
	Value          float64    `json:"value"`
	Value2         *float64   `json:"value2"`
	SugarContext   string     `json:"sugar_context"`
	MeasuredAt     *time.Time `json:"measured_at"` // default: now
	Note           string     `json:"note"`
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }

func (in *Input) normalize(now time.Time) error {
	in.FamilyMemberID = strings.TrimSpace(in.FamilyMemberID)
	in.Kind = strings.TrimSpace(in.Kind)
	in.SugarContext = strings.TrimSpace(in.SugarContext)
	in.Note = strings.TrimSpace(in.Note)
	if in.FamilyMemberID != "" && uuid.Validate(in.FamilyMemberID) != nil {
		return apperr.Validation("family_member_id must be a UUID")
	}
	if utf8.RuneCountInString(in.Note) > 300 {
		return apperr.Validation("note must be at most 300 characters")
	}
	if in.MeasuredAt == nil {
		in.MeasuredAt = &now
	}
	switch {
	case in.MeasuredAt.After(now.Add(5 * time.Minute)):
		return apperr.Validation("measured_at cannot be in the future")
	case in.MeasuredAt.Before(now.AddDate(-2, 0, 0)):
		return apperr.Validation("measured_at must be within the last 2 years")
	}
	inRange := func(v, lo, hi float64) bool { return v >= lo && v <= hi }

	switch in.Kind {
	case "bp":
		if in.Value2 == nil {
			return apperr.Validation("value2 (diastolic) is required for blood pressure")
		}
		in.Value, *in.Value2 = math.Round(in.Value), math.Round(*in.Value2)
		switch {
		case !inRange(in.Value, 50, 260):
			return apperr.Validation("systolic pressure must be 50-260 mmHg")
		case !inRange(*in.Value2, 30, 160):
			return apperr.Validation("diastolic pressure must be 30-160 mmHg")
		case *in.Value2 >= in.Value:
			return apperr.Validation("diastolic pressure must be lower than systolic")
		}
	case "sugar":
		in.Value = round1(in.Value)
		if in.SugarContext == "" {
			in.SugarContext = "random"
		}
		switch {
		case !inRange(in.Value, 1, 35):
			return apperr.Validation("blood sugar must be 1-35 mmol/L")
		case in.SugarContext != "fasting" && in.SugarContext != "after_meal" && in.SugarContext != "random":
			return apperr.Validation("sugar_context must be fasting, after_meal or random")
		}
	case "weight":
		in.Value = round1(in.Value)
		if !inRange(in.Value, 0.5, 300) {
			return apperr.Validation("weight must be 0.5-300 kg")
		}
	case "pulse":
		in.Value = math.Round(in.Value)
		if !inRange(in.Value, 30, 220) {
			return apperr.Validation("pulse must be 30-220 a minute")
		}
	default:
		return apperr.Validation("kind must be bp, sugar, weight or pulse")
	}
	if in.Kind != "bp" {
		in.Value2 = nil
	}
	if in.Kind != "sugar" {
		in.SugarContext = ""
	}
	return nil
}

// level is a rough guide for adults, shown next to a reading. It is not a
// diagnosis; the doctor reads the numbers.
func level(r Reading) *string {
	var l string
	switch r.Kind {
	case "bp":
		dia := 0.0
		if r.Value2 != nil {
			dia = *r.Value2
		}
		switch {
		case r.Value >= 140 || dia >= 90:
			l = "high"
		case r.Value < 90 || dia < 60:
			l = "low"
		default:
			l = "normal"
		}
	case "sugar":
		high := 11.1
		if r.SugarContext != nil && *r.SugarContext == "fasting" {
			high = 7.0
		}
		switch {
		case r.Value < 3.9:
			l = "low"
		case r.Value >= high:
			l = "high"
		default:
			l = "normal"
		}
	case "pulse":
		switch {
		case r.Value < 50:
			l = "low"
		case r.Value > 100:
			l = "high"
		default:
			l = "normal"
		}
	default:
		return nil
	}
	return &l
}

type Store struct {
	db  *pgxpool.Pool
	now func() time.Time
}

func NewStore(db *pgxpool.Pool) *Store { return &Store{db: db, now: time.Now} }

var errNotFound = apperr.NotFound("reading not found")

const readingSelect = `SELECT id, family_member_id, kind, value::float8, value2::float8, sugar_context, measured_at, note
	FROM vital_readings`

func collect(rows pgx.Rows, err error) ([]Reading, error) {
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Reading, error) {
		var r Reading
		err := row.Scan(&r.ID, &r.FamilyMemberID, &r.Kind, &r.Value, &r.Value2, &r.SugarContext, &r.MeasuredAt, &r.Note)
		r.Level = level(r)
		return r, err
	})
	if out == nil {
		out = []Reading{}
	}
	return out, err
}

// List returns the owner's readings for one person ("self" or a family
// member's id) from the last days, newest first; kind "" means all kinds.
func (s *Store) List(ctx context.Context, ownerID, person, kind string, days int) ([]Reading, error) {
	var member *string
	switch {
	case person == "" || person == "self":
	case uuid.Validate(person) == nil:
		member = &person
	default:
		return nil, apperr.Validation("person must be self or a family member id")
	}
	if kind != "" && kind != "bp" && kind != "sugar" && kind != "weight" && kind != "pulse" {
		return nil, apperr.Validation("kind must be bp, sugar, weight or pulse")
	}
	if days <= 0 || days > MaxDays {
		days = MaxDays
	}
	return collect(s.db.Query(ctx, readingSelect+`
		WHERE owner_id = $1 AND family_member_id IS NOT DISTINCT FROM $2::uuid
		  AND ($3 = '' OR kind = $3) AND measured_at > $4
		ORDER BY measured_at DESC, created_at DESC`,
		ownerID, member, kind, s.now().AddDate(0, 0, -days)))
}

func (s *Store) Add(ctx context.Context, ownerID string, in Input) (Reading, error) {
	if err := in.normalize(s.now()); err != nil {
		return Reading{}, err
	}
	if err := family.Check(ctx, s.db, ownerID, in.FamilyMemberID); err != nil {
		return Reading{}, err
	}
	var n int
	if err := s.db.QueryRow(ctx, `SELECT count(*) FROM vital_readings WHERE owner_id = $1`, ownerID).Scan(&n); err != nil {
		return Reading{}, err
	}
	if n >= MaxReadings {
		return Reading{}, apperr.Conflict("you can keep at most %d readings; delete old ones first", MaxReadings)
	}
	rs, err := collect(s.db.Query(ctx, `
		INSERT INTO vital_readings (owner_id, family_member_id, kind, value, value2, sugar_context, measured_at, note)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		RETURNING id, family_member_id, kind, value::float8, value2::float8, sugar_context, measured_at, note`,
		ownerID, nullIfEmpty(in.FamilyMemberID), in.Kind, in.Value, in.Value2, nullIfEmpty(in.SugarContext),
		*in.MeasuredAt, nullIfEmpty(in.Note)))
	if err != nil {
		return Reading{}, err
	}
	return rs[0], nil
}

func (s *Store) Delete(ctx context.Context, ownerID, id string) error {
	tag, err := s.db.Exec(ctx, `DELETE FROM vital_readings WHERE id = $1 AND owner_id = $2`, id, ownerID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errNotFound
	}
	return nil
}

func nullIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// Shared is the log of the person a visit is for, as the patient or the
// visit's doctor sees it.
type Shared struct {
	Shared     bool      `json:"shared"`
	PersonName string    `json:"person_name"`
	Readings   []Reading `json:"readings"` // empty for the doctor until shared
}

// visit describes an appointment or consultation and who may see its log.
type visit struct {
	table      string // appointments or consultations
	shareable  string // statuses in which the patient can share
	doctorSees string // statuses in which the doctor sees a shared log
}

var (
	appointmentVisit  = visit{"appointments", "'confirmed', 'completed'", "'confirmed', 'completed'"}
	consultationVisit = visit{"consultations", "'requested', 'accepted', 'active', 'completed'", "'accepted', 'active', 'completed'"}
)

func (s *Store) view(ctx context.Context, v visit, userID, id string) (Shared, error) {
	var patientID, doctorID string
	var member *string
	var shared, doctorSees bool
	var out Shared
	err := s.db.QueryRow(ctx, `
		SELECT x.patient_id, x.doctor_id, x.family_member_id, x.vitals_shared_at IS NOT NULL,
		       x.status IN (`+v.doctorSees+`), COALESCE(fm.name, u.name)
		FROM `+v.table+` x
		JOIN users u ON u.id = x.patient_id
		LEFT JOIN family_members fm ON fm.id = x.family_member_id
		WHERE x.id = $1 AND $2 IN (x.patient_id, x.doctor_id)`, id, userID).
		Scan(&patientID, &doctorID, &member, &shared, &doctorSees, &out.PersonName)
	if errors.Is(err, pgx.ErrNoRows) {
		return Shared{}, apperr.NotFound("%s not found", strings.TrimSuffix(v.table, "s"))
	}
	if err != nil {
		return Shared{}, err
	}
	out.Shared = shared
	out.Readings = []Reading{}
	if userID == doctorID && userID != patientID && !(shared && doctorSees) {
		return out, nil
	}
	out.Readings, err = collect(s.db.Query(ctx, readingSelect+`
		WHERE owner_id = $1 AND family_member_id IS NOT DISTINCT FROM $2::uuid AND measured_at > $3
		ORDER BY measured_at DESC, created_at DESC`, patientID, member, s.now().AddDate(0, 0, -SharedDays)))
	return out, err
}

func (s *Store) share(ctx context.Context, v visit, ownerID, id string, on bool) (Shared, error) {
	tag, err := s.db.Exec(ctx, `
		UPDATE `+v.table+` SET vitals_shared_at = CASE WHEN $3 THEN COALESCE(vitals_shared_at, now()) END
		WHERE id = $1 AND patient_id = $2 AND (NOT $3 OR status IN (`+v.shareable+`))`, id, ownerID, on)
	if err != nil {
		return Shared{}, err
	}
	if tag.RowsAffected() == 0 {
		var exists bool
		if err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM `+v.table+` WHERE id = $1 AND patient_id = $2)`,
			id, ownerID).Scan(&exists); err != nil {
			return Shared{}, err
		}
		if !exists {
			return Shared{}, apperr.NotFound("%s not found", strings.TrimSuffix(v.table, "s"))
		}
		return Shared{}, apperr.Conflict("the health log can't be shared with a cancelled or turned-down visit")
	}
	return s.view(ctx, v, ownerID, id)
}

// ForAppointment: the patient sees the log and whether it is shared; the
// doctor sees it once shared, while the appointment is confirmed or completed.
func (s *Store) ForAppointment(ctx context.Context, userID, id string) (Shared, error) {
	return s.view(ctx, appointmentVisit, userID, id)
}

func (s *Store) ForConsultation(ctx context.Context, userID, id string) (Shared, error) {
	return s.view(ctx, consultationVisit, userID, id)
}

func (s *Store) ShareWithAppointment(ctx context.Context, ownerID, id string, on bool) (Shared, error) {
	return s.share(ctx, appointmentVisit, ownerID, id, on)
}

func (s *Store) ShareWithConsultation(ctx context.Context, ownerID, id string, on bool) (Shared, error) {
	return s.share(ctx, consultationVisit, ownerID, id, on)
}
