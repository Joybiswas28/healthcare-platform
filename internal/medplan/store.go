// Package medplan turns a prescription into a daily medicine schedule: the
// patient is reminded at their morning, noon and night times and ticks off
// each dose they take.
package medplan

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"healthcare-platform/internal/platform/apperr"
	"healthcare-platform/internal/platform/database"
)

var Dhaka = time.FixedZone("Asia/Dhaka", 6*60*60)

const (
	maxItems = 20
	// A plan may start a few days back (the patient started the course before
	// setting reminders) or up to a month ahead.
	maxBackfillDays = 7
	maxAheadDays    = 30
)

// Default times of day, used for a new plan's draft.
var DefaultTimes = Times{Morning: "08:00", Noon: "14:00", Night: "21:00"}

type Times struct {
	Morning string `json:"morning"`
	Noon    string `json:"noon"`
	Night   string `json:"night"`
}

func (t Times) of(slot int) string { return [3]string{t.Morning, t.Noon, t.Night}[slot] }

// Item is one medicine of a plan.
type Item struct {
	Index        int    `json:"index"` // position on the prescription
	Name         string `json:"name"`
	Strength     string `json:"strength"`
	Form         string `json:"form"`
	Instructions string `json:"instructions"`
	Morning      string `json:"morning"` // amount, empty for none
	Noon         string `json:"noon"`
	Night        string `json:"night"`
	Days         int    `json:"days"`
	EndDate      string `json:"end_date"`
}

func (it Item) amount(slot int) string { return [3]string{it.Morning, it.Noon, it.Night}[slot] }

// Dose is one medicine to take at one time of day.
type Dose struct {
	Index    int    `json:"index"`
	Name     string `json:"name"`
	Strength string `json:"strength"`
	Amount   string `json:"amount"`
	Taken    bool   `json:"taken"`
}

// SlotDoses are the doses of one time of day.
type SlotDoses struct {
	Slot  string `json:"slot"`
	Time  string `json:"time"`
	Doses []Dose `json:"doses"`
}

type Plan struct {
	ID             string `json:"id"`
	PrescriptionID string `json:"prescription_id"`
	ForName        string `json:"for_name"` // the patient named on the prescription
	DoctorName     string `json:"doctor_name"`
	StartDate      string `json:"start_date"`
	EndDate        string `json:"end_date"`
	Times          Times  `json:"times"`
	SMS            bool   `json:"sms"`
	Stopped        bool   `json:"stopped"`
	Items          []Item `json:"items"`
	// Today's schedule; empty when the plan doesn't run today.
	Today []SlotDoses `json:"today"`
	// Doses due from the start until now, and how many of them were ticked off.
	DueSoFar   int `json:"due_so_far"`
	TakenSoFar int `json:"taken_so_far"`
}

// DraftItem is a prescription medicine with the schedule read from it.
type DraftItem struct {
	Index        int    `json:"index"`
	Name         string `json:"name"`
	Strength     string `json:"strength"`
	Form         string `json:"form"`
	Dosage       string `json:"dosage"`
	Duration     string `json:"duration"`
	Instructions string `json:"instructions"`
	Morning      string `json:"morning"`
	Noon         string `json:"noon"`
	Night        string `json:"night"`
	Days         int    `json:"days"`       // 0 when the duration couldn't be read
	Understood   bool   `json:"understood"` // the dosage read as a morning+noon+night schedule
}

type Draft struct {
	StartDate string      `json:"start_date"`
	Times     Times       `json:"times"`
	Items     []DraftItem `json:"items"`
}

type ItemInput struct {
	Index   int    `json:"index"`
	Morning string `json:"morning"`
	Noon    string `json:"noon"`
	Night   string `json:"night"`
	Days    int    `json:"days"`
}

type Input struct {
	StartDate string      `json:"start_date"`
	Times     Times       `json:"times"`
	SMS       bool        `json:"sms"`
	Items     []ItemInput `json:"items"`
}

type Store struct {
	db  *pgxpool.Pool
	now func() time.Time
}

func NewStore(db *pgxpool.Pool) *Store { return &Store{db: db, now: time.Now} }

func (s *Store) today() time.Time {
	n := s.now().In(Dhaka)
	return time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, Dhaka)
}

var errNotFound = apperr.NotFound("medicine reminder not found")

// ---------------------------------------------------------------- prescriptions

type rxMedicine struct {
	Name         string `json:"name"`
	Strength     string `json:"strength"`
	Form         string `json:"form"`
	Dosage       string `json:"dosage"`
	Duration     string `json:"duration"`
	Instructions string `json:"instructions"`
}

// loadPrescription returns the medicines of a valid prescription of the patient.
func loadPrescription(ctx context.Context, q database.Querier, patientID, rxID string) ([]rxMedicine, error) {
	var raw []byte
	var status string
	err := q.QueryRow(ctx, `SELECT medicines, status FROM prescriptions WHERE id = $1 AND patient_id = $2`,
		rxID, patientID).Scan(&raw, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apperr.NotFound("prescription not found")
	}
	if err != nil {
		return nil, err
	}
	if status != "issued" {
		return nil, apperr.Conflict("this prescription was revoked by the doctor")
	}
	var meds []rxMedicine
	if err := json.Unmarshal(raw, &meds); err != nil {
		return nil, err
	}
	return meds, nil
}

// Draft reads a schedule from the prescription for the patient to check.
func (s *Store) Draft(ctx context.Context, patientID, rxID string) (Draft, error) {
	meds, err := loadPrescription(ctx, s.db, patientID, rxID)
	if err != nil {
		return Draft{}, err
	}
	d := Draft{StartDate: s.today().Format(time.DateOnly), Times: DefaultTimes, Items: []DraftItem{}}
	for i, m := range meds {
		amounts, ok := ParseDosage(m.Dosage)
		d.Items = append(d.Items, DraftItem{
			Index: i, Name: m.Name, Strength: m.Strength, Form: m.Form, Dosage: m.Dosage, Duration: m.Duration,
			Instructions: m.Instructions, Morning: amounts[0], Noon: amounts[1], Night: amounts[2],
			Days: ParseDuration(m.Duration), Understood: ok,
		})
	}
	return d, nil
}

// ---------------------------------------------------------------- saving

var clockRE = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)

func (s *Store) validate(in *Input, meds []rxMedicine) error {
	start, err := time.ParseInLocation(time.DateOnly, strings.TrimSpace(in.StartDate), Dhaka)
	if err != nil {
		return apperr.Validation("start_date must be in YYYY-MM-DD format")
	}
	today := s.today()
	if start.Before(today.AddDate(0, 0, -maxBackfillDays)) || start.After(today.AddDate(0, 0, maxAheadDays)) {
		return apperr.Validation("start_date must be within %d days back and %d days ahead", maxBackfillDays, maxAheadDays)
	}
	in.StartDate = start.Format(time.DateOnly)
	for _, t := range []string{in.Times.Morning, in.Times.Noon, in.Times.Night} {
		if !clockRE.MatchString(t) {
			return apperr.Validation("times must be HH:MM")
		}
	}
	if !(in.Times.Morning < in.Times.Noon && in.Times.Noon < in.Times.Night) {
		return apperr.Validation("the morning time must be before noon, and noon before night")
	}
	if len(in.Items) == 0 || len(in.Items) > maxItems {
		return apperr.Validation("choose 1-%d medicines", maxItems)
	}
	seen := map[int]bool{}
	for i := range in.Items {
		it := &in.Items[i]
		if it.Index < 0 || it.Index >= len(meds) || seen[it.Index] {
			return apperr.Validation("items must be different medicines of the prescription")
		}
		seen[it.Index] = true
		some := false
		for _, a := range []*string{&it.Morning, &it.Noon, &it.Night} {
			v, ok := NormalizeAmount(*a)
			if !ok {
				return apperr.Validation("%s: an amount must be like 1, ½ or 1½", meds[it.Index].Name)
			}
			*a = v
			some = some || v != ""
		}
		if !some {
			return apperr.Validation("%s: choose at least one time of day", meds[it.Index].Name)
		}
		if it.Days < 1 || it.Days > 365 {
			return apperr.Validation("%s: days must be 1-365", meds[it.Index].Name)
		}
	}
	return nil
}

// Save starts reminders for a prescription, replacing any running plan for it.
func (s *Store) Save(ctx context.Context, patientID, rxID string, in Input) (Plan, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return Plan{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	meds, err := loadPrescription(ctx, tx, patientID, rxID)
	if err != nil {
		return Plan{}, err
	}
	if err := s.validate(&in, meds); err != nil {
		return Plan{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE medicine_plans SET stopped_at = now() WHERE prescription_id = $1 AND stopped_at IS NULL`,
		rxID); err != nil {
		return Plan{}, err
	}
	var id string
	if err := tx.QueryRow(ctx, `
		INSERT INTO medicine_plans (patient_id, prescription_id, start_date, morning_time, noon_time, night_time, sms)
		VALUES ($1, $2, $3::date, $4::time, $5::time, $6::time, $7) RETURNING id`,
		patientID, rxID, in.StartDate, in.Times.Morning, in.Times.Noon, in.Times.Night, in.SMS).Scan(&id); err != nil {
		return Plan{}, err
	}
	for _, it := range in.Items {
		m := meds[it.Index]
		if _, err := tx.Exec(ctx, `
			INSERT INTO medicine_plan_items (plan_id, idx, name, strength, form, instructions, morning, noon, night, days)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
			id, it.Index, m.Name, m.Strength, m.Form, m.Instructions, it.Morning, it.Noon, it.Night, it.Days); err != nil {
			return Plan{}, err
		}
	}
	p, err := s.load(ctx, tx, `mp.id = $1`, id)
	if err != nil {
		return Plan{}, err
	}
	return p[0], tx.Commit(ctx)
}

// ---------------------------------------------------------------- reading

const planSelect = `
SELECT mp.id, mp.prescription_id, rx.patient_name, rx.doctor_name,
       to_char(mp.start_date, 'YYYY-MM-DD'), to_char(mp.morning_time, 'HH24:MI'),
       to_char(mp.noon_time, 'HH24:MI'), to_char(mp.night_time, 'HH24:MI'), mp.sms,
       mp.stopped_at IS NOT NULL OR rx.status <> 'issued'
FROM medicine_plans mp
JOIN prescriptions rx ON rx.id = mp.prescription_id`

// load returns the plans matching where, with their items, today's doses and
// the doses taken so far.
func (s *Store) load(ctx context.Context, q database.Querier, where string, args ...any) ([]Plan, error) {
	rows, err := q.Query(ctx, planSelect+` WHERE `+where+` ORDER BY mp.created_at DESC`, args...)
	if err != nil {
		return nil, err
	}
	plans, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Plan, error) {
		var p Plan
		err := r.Scan(&p.ID, &p.PrescriptionID, &p.ForName, &p.DoctorName, &p.StartDate,
			&p.Times.Morning, &p.Times.Noon, &p.Times.Night, &p.SMS, &p.Stopped)
		return p, err
	})
	if err != nil || len(plans) == 0 {
		return plans, err
	}
	ids := make([]string, len(plans))
	for i, p := range plans {
		ids[i] = p.ID
	}

	items := map[string][]Item{}
	rows, err = q.Query(ctx, `
		SELECT plan_id, idx, name, strength, form, instructions, morning, noon, night, days
		FROM medicine_plan_items WHERE plan_id = ANY($1) ORDER BY idx`, ids)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var planID string
		var it Item
		if err := rows.Scan(&planID, &it.Index, &it.Name, &it.Strength, &it.Form, &it.Instructions,
			&it.Morning, &it.Noon, &it.Night, &it.Days); err != nil {
			rows.Close()
			return nil, err
		}
		items[planID] = append(items[planID], it)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	type doseKey struct {
		plan string
		idx  int
		date string
		slot string
	}
	taken := map[doseKey]bool{}
	rows, err = q.Query(ctx, `
		SELECT plan_id, idx, to_char(dose_date, 'YYYY-MM-DD'), slot FROM medicine_doses WHERE plan_id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var k doseKey
		if err := rows.Scan(&k.plan, &k.idx, &k.date, &k.slot); err != nil {
			rows.Close()
			return nil, err
		}
		taken[k] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	now := s.now().In(Dhaka)
	today := s.today()
	for i := range plans {
		p := &plans[i]
		start, _ := time.ParseInLocation(time.DateOnly, p.StartDate, Dhaka)
		p.Items = items[p.ID]
		if p.Items == nil {
			p.Items = []Item{}
		}
		p.Today = []SlotDoses{}
		end := start
		for j := range p.Items {
			it := &p.Items[j]
			itemEnd := start.AddDate(0, 0, it.Days-1)
			it.EndDate = itemEnd.Format(time.DateOnly)
			if itemEnd.After(end) {
				end = itemEnd
			}
			// Doses due from the start until now.
			for d := start; !d.After(itemEnd) && !d.After(today); d = d.AddDate(0, 0, 1) {
				date := d.Format(time.DateOnly)
				for slot := range Slots {
					if it.amount(slot) == "" || (d.Equal(today) && now.Format("15:04") < p.Times.of(slot)) {
						continue
					}
					p.DueSoFar++
					if taken[doseKey{p.ID, it.Index, date, Slots[slot]}] {
						p.TakenSoFar++
					}
				}
			}
		}
		p.EndDate = end.Format(time.DateOnly)
		if p.Stopped || today.Before(start) || today.After(end) {
			continue
		}
		date := today.Format(time.DateOnly)
		for slot, name := range Slots {
			sd := SlotDoses{Slot: name, Time: p.Times.of(slot), Doses: []Dose{}}
			for _, it := range p.Items {
				if a := it.amount(slot); a != "" && it.EndDate >= date {
					sd.Doses = append(sd.Doses, Dose{Index: it.Index, Name: it.Name, Strength: it.Strength, Amount: a,
						Taken: taken[doseKey{p.ID, it.Index, date, name}]})
				}
			}
			if len(sd.Doses) > 0 {
				p.Today = append(p.Today, sd)
			}
		}
	}
	return plans, nil
}

// ForPrescription returns the running plan for a prescription, if any.
func (s *Store) ForPrescription(ctx context.Context, patientID, rxID string) (*Plan, error) {
	ps, err := s.load(ctx, s.db, `mp.prescription_id = $1 AND mp.patient_id = $2 AND mp.stopped_at IS NULL`, rxID, patientID)
	if err != nil || len(ps) == 0 {
		return nil, err
	}
	return &ps[0], nil
}

// Running returns the patient's plans that have not been stopped and have not
// ended more than a day ago, newest first.
func (s *Store) Running(ctx context.Context, patientID string) ([]Plan, error) {
	ps, err := s.load(ctx, s.db, `mp.patient_id = $1 AND mp.stopped_at IS NULL AND rx.status = 'issued'`, patientID)
	if err != nil {
		return nil, err
	}
	yesterday := s.today().AddDate(0, 0, -1).Format(time.DateOnly)
	out := []Plan{}
	for _, p := range ps {
		if p.EndDate >= yesterday {
			out = append(out, p)
		}
	}
	return out, nil
}

func (s *Store) get(ctx context.Context, patientID, planID string) (Plan, error) {
	ps, err := s.load(ctx, s.db, `mp.id = $1 AND mp.patient_id = $2`, planID, patientID)
	if err != nil {
		return Plan{}, err
	}
	if len(ps) == 0 {
		return Plan{}, errNotFound
	}
	return ps[0], nil
}

// ---------------------------------------------------------------- doses

// MarkDose ticks off (or unticks) one dose of a running plan, today or earlier.
func (s *Store) MarkDose(ctx context.Context, patientID, planID string, index int, rawDate, slot string, taken bool) (Plan, error) {
	p, err := s.get(ctx, patientID, planID)
	if err != nil {
		return Plan{}, err
	}
	if p.Stopped {
		return Plan{}, apperr.Conflict("these reminders were stopped")
	}
	slotIdx := -1
	for i, name := range Slots {
		if name == slot {
			slotIdx = i
		}
	}
	if slotIdx < 0 {
		return Plan{}, apperr.Validation("slot must be morning, noon or night")
	}
	date, err := time.ParseInLocation(time.DateOnly, strings.TrimSpace(rawDate), Dhaka)
	if err != nil {
		return Plan{}, apperr.Validation("date must be in YYYY-MM-DD format")
	}
	d := date.Format(time.DateOnly)
	if date.After(s.today()) {
		return Plan{}, apperr.Validation("a dose can't be marked before its day")
	}
	var item *Item
	for i := range p.Items {
		if p.Items[i].Index == index {
			item = &p.Items[i]
		}
	}
	if item == nil || item.amount(slotIdx) == "" || d < p.StartDate || d > item.EndDate {
		return Plan{}, apperr.Validation("that medicine is not scheduled then")
	}
	if taken {
		_, err = s.db.Exec(ctx, `
			INSERT INTO medicine_doses (plan_id, idx, dose_date, slot, taken_at) VALUES ($1, $2, $3::date, $4, $5)
			ON CONFLICT DO NOTHING`, planID, index, d, slot, s.now())
	} else {
		_, err = s.db.Exec(ctx, `DELETE FROM medicine_doses WHERE plan_id = $1 AND idx = $2 AND dose_date = $3::date AND slot = $4`,
			planID, index, d, slot)
	}
	if err != nil {
		return Plan{}, err
	}
	return s.get(ctx, patientID, planID)
}

// Stop ends a plan's reminders.
func (s *Store) Stop(ctx context.Context, patientID, planID string) error {
	tag, err := s.db.Exec(ctx, `UPDATE medicine_plans SET stopped_at = now() WHERE id = $1 AND patient_id = $2 AND stopped_at IS NULL`,
		planID, patientID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errNotFound
	}
	return nil
}
