"use client";

import { useRouter, useSearchParams } from "next/navigation";
import { useEffect, useState, type FormEvent } from "react";
import { ageYears } from "@/components/family";
import { RequireAuth } from "@/components/require-auth";
import { TextArea } from "@/components/textarea";
import { Alert, Button, Card, Field, Select, Spinner } from "@/components/ui";
import { api, errorMessage, type Medicine, type PrescriptionInput } from "@/lib/api/client";
import { prettyDate, todayInDhaka } from "@/lib/format";
import { T } from "@/components/t";
import { useT } from "@/components/use-lang";

const MAX_MEDICINES = 30;
const MAX_INVESTIGATIONS = 20;

const FOLLOW_UP_AFTER = [
  { label: "After 7 days", days: 7 },
  { label: "After 14 days", days: 14 },
  { label: "After 1 month", days: 30 },
];

// "2026-11-17" + 7 -> "2026-11-24"
function addDays(iso: string, days: number): string {
  return new Date(Date.parse(iso) + days * 86_400_000).toISOString().slice(0, 10);
}

const EMPTY_MEDICINE: Medicine = { form: "Tab.", name: "", strength: "", dosage: "", duration: "", instructions: "" };

// Who the prescription is for. It comes from the URL: either ?consultation_id=
// (from a consultation) or ?appointment_id= (from the day's patient list).
type Source = { kind: "consultation" | "appointment"; id: string; date?: string };

export function PrescriptionForm() {
  const params = useSearchParams();
  const consultation = params.get("consultation_id");
  const appointment = params.get("appointment_id");
  const source: Source | null = consultation
    ? { kind: "consultation", id: consultation }
    : appointment
      ? { kind: "appointment", id: appointment, date: params.get("date") ?? undefined }
      : null;

  return (
    <RequireAuth>
      {(user) =>
        user.role !== "doctor" ? (
          <p className="text-sm text-slate-600"><T>Only doctors can write prescriptions.</T></p>
        ) : !source ? (
          <Alert kind="info">
            <T>Open a consultation or your patient list and choose &quot;Write prescription&quot; from there.</T>
          </Alert>
        ) : (
          <Form source={source} />
        )
      }
    </RequireAuth>
  );
}

function Form({ source }: { source: Source }) {
  const router = useRouter();
  const t = useT();
  const [context, setContext] = useState<string | null>(null);
  // A family member's age and gender are known from their profile.
  const [known, setKnown] = useState<{ age?: string; gender?: string }>({});
  const [medicines, setMedicines] = useState<Medicine[]>([{ ...EMPTY_MEDICINE }]);
  const [investigations, setInvestigations] = useState<string[]>([]);
  const [followUp, setFollowUp] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  // Show who this is for, so the doctor can't prescribe to the wrong patient by accident.
  useEffect(() => {
    if (source.kind === "consultation") {
      api
        .GET("/api/v1/consultations/{consultationID}", { params: { path: { consultationID: source.id } } })
        .then(({ data, error }) =>
          {
            if (!data) return setError(errorMessage(error));
            setKnown(knownPerson(data.patient_birth_date, data.patient_gender, t));
            setContext(`${data.patient_name} · ${t("Consultation")}: ${data.subject}`);
          },
        );
    } else {
      // The doctor's day list is the only appointment lookup the API offers.
      api
        .GET("/api/v1/doctor/appointments", { params: { query: { date: source.date || undefined } } })
        .then(({ data, error }) => {
          const a = data?.appointments?.find((x) => x.id === source.id);
          if (a) setKnown(knownPerson(a.patient_birth_date, a.patient_gender, t));
          if (a) setContext(
              `${a.patient_name} · ${t("Serial {serial} on {date} at {place}", { serial: a.serial_no ?? 0, date: prettyDate(a.date), place: a.chamber_name })}`,
            );
          else if (data) setContext(t("Patient from your appointment list"));
          else setError(errorMessage(error));
        });
    }
  }, [source.kind, source.id, source.date, t]);

  function updateMedicine(i: number, field: keyof Medicine, value: string) {
    setMedicines((prev) => prev.map((m, j) => (j === i ? { ...m, [field]: value } : m)));
  }

  async function onSubmit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const form = new FormData(e.currentTarget);
    const text = (name: string) => String(form.get(name) ?? "").trim() || undefined;

    const meds = medicines
      .map((m) => Object.fromEntries(Object.entries(m).map(([k, v]) => [k, (v ?? "").trim()])) as Medicine)
      .filter((m) => m.name);
    if (!text("chief_complaints") && !text("diagnosis")) {
      setError(t("Write the chief complaints or the diagnosis (or both)."));
      return;
    }
    const incomplete = meds.find((m) => !m.dosage || !m.duration);
    if (incomplete) {
      setError(t("Add the dosage and duration for {name}.", { name: incomplete.name }));
      return;
    }

    const body: PrescriptionInput = {
      [source.kind === "consultation" ? "consultation_id" : "appointment_id"]: source.id,
      patient_age: text("patient_age"),
      patient_gender: text("patient_gender") as PrescriptionInput["patient_gender"],
      chief_complaints: text("chief_complaints"),
      diagnosis: text("diagnosis"),
      medicines: meds.map((m) => ({
        ...m,
        strength: m.strength || undefined,
        form: m.form || undefined,
        instructions: m.instructions || undefined,
      })),
      investigations: investigations.map((s) => s.trim()).filter(Boolean),
      advice: text("advice"),
      follow_up_date: text("follow_up_date"),
    };
    if (!confirm(t("Issue this prescription? It can't be edited afterwards, only revoked."))) return;

    setBusy(true);
    setError("");
    const { data, error } = await api.POST("/api/v1/prescriptions", { body });
    setBusy(false);
    if (data?.id) router.push(`/prescriptions/${data.id}`);
    else setError(errorMessage(error));
  }

  if (context === null && !error) return <Spinner />;

  const input =
    "w-full rounded-lg border border-slate-300 bg-surface px-2 py-1.5 text-sm outline-none focus:border-teal-600 focus:ring-2 focus:ring-teal-600/20";

  return (
    <form onSubmit={onSubmit} className="space-y-4">
      {context && <Alert kind="info">
          <T>For:</T> {context}
        </Alert>}

      <Card className="space-y-4">
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label="Patient's age" name="patient_age" placeholder={t("e.g. 34 years")} maxLength={30} defaultValue={known.age} />
          <Select label="Gender" name="patient_gender" defaultValue={known.gender ?? ""}>
            <option value="">—</option>
            <option value="male">{t("Male")}</option>
            <option value="female">{t("Female")}</option>
            <option value="other">{t("Other")}</option>
          </Select>
        </div>
        <TextArea label="Chief complaints" name="chief_complaints" rows={2} />
        <TextArea label="Diagnosis" name="diagnosis" rows={2} />
      </Card>

      <Card className="space-y-3">
        <div className="flex items-center justify-between">
          <h2 className="font-semibold text-slate-900"><T>Medicines (Rx)</T></h2>
          <Button
            type="button"
            variant="secondary"
            disabled={medicines.length >= MAX_MEDICINES}
            onClick={() => setMedicines((prev) => [...prev, { ...EMPTY_MEDICINE }])}
          >
            + <T>Add medicine</T>
          </Button>
        </div>
        {medicines.map((m, i) => (
          <fieldset key={i} className="rounded-lg border border-slate-200 p-3">
            <legend className="px-1 text-xs text-slate-500">
              <T vars={{ n: i + 1 }}>{"Medicine {n}"}</T>
            </legend>
            <div className="grid gap-2 sm:grid-cols-[5rem_1fr_7rem]">
              <input aria-label={t("Form")} placeholder="Tab." value={m.form ?? ""} onChange={(e) => updateMedicine(i, "form", e.target.value)} className={input} />
              <input aria-label={t("Name")} placeholder={t("Name, e.g. Napa")} value={m.name} onChange={(e) => updateMedicine(i, "name", e.target.value)} className={input} />
              <input aria-label={t("Strength")} placeholder="500 mg" value={m.strength ?? ""} onChange={(e) => updateMedicine(i, "strength", e.target.value)} className={input} />
            </div>
            <div className="mt-2 grid gap-2 sm:grid-cols-[7rem_7rem_1fr_auto]">
              <input aria-label={t("Dosage")} placeholder="1+0+1" value={m.dosage} onChange={(e) => updateMedicine(i, "dosage", e.target.value)} className={input} />
              <input aria-label={t("Duration")} placeholder={t("5 days")} value={m.duration} onChange={(e) => updateMedicine(i, "duration", e.target.value)} className={input} />
              <input
                aria-label={t("Instructions")}
                placeholder={t("after meal")}
                value={m.instructions ?? ""}
                onChange={(e) => updateMedicine(i, "instructions", e.target.value)}
                className={input}
              />
              <button
                type="button"
                onClick={() => setMedicines((prev) => prev.filter((_, j) => j !== i))}
                className="rounded-lg px-2 text-sm text-red-700 hover:bg-red-50"
                aria-label={t("Remove medicine {n}", { n: i + 1 })}
              >
                <T>Remove</T>
              </button>
            </div>
          </fieldset>
        ))}
      </Card>

      <Card className="space-y-3">
        <div className="flex items-center justify-between">
          <h2 className="font-semibold text-slate-900"><T>Investigations</T></h2>
          <Button
            type="button"
            variant="secondary"
            disabled={investigations.length >= MAX_INVESTIGATIONS}
            onClick={() => setInvestigations((prev) => [...prev, ""])}
          >
            + <T>Add test</T>
          </Button>
        </div>
        {investigations.length === 0 && <p className="text-sm text-slate-500"><T>No tests.</T></p>}
        {investigations.map((test, i) => (
          <div key={i} className="flex gap-2">
            <input
              aria-label={t("Test {n}", { n: i + 1 })}
              placeholder="e.g. CBC"
              value={test}
              onChange={(e) => setInvestigations((prev) => prev.map((x, j) => (j === i ? e.target.value : x)))}
              className={input}
            />
            <button
              type="button"
              onClick={() => setInvestigations((prev) => prev.filter((_, j) => j !== i))}
              className="rounded-lg px-2 text-sm text-red-700 hover:bg-red-50"
            >
              <T>Remove</T>
            </button>
          </div>
        ))}
      </Card>

      <Card className="space-y-4">
        <TextArea label="Advice" name="advice" rows={3} maxLength={2000} />
        <div className="space-y-2">
          <Field
            label="Follow-up date (optional)"
            name="follow_up_date"
            type="date"
            min={todayInDhaka()}
            value={followUp}
            onChange={(e) => setFollowUp(e.target.value)}
          />
          <div className="flex flex-wrap gap-2">
            {FOLLOW_UP_AFTER.map(({ label, days }) => {
              const d = addDays(todayInDhaka(), days);
              return (
                <button
                  key={days}
                  type="button"
                  onClick={() => setFollowUp(followUp === d ? "" : d)}
                  aria-pressed={followUp === d}
                  className={`rounded-full border px-3 py-1 text-xs ${
                    followUp === d ? "border-teal-700 bg-teal-700 text-white" : "border-slate-300 bg-surface hover:border-teal-600"
                  }`}
                >
                  <T>{label}</T>
                </button>
              );
            })}
          </div>
          <p className="text-xs text-slate-500">
            <T>The patient can book it from the prescription and is reminded three days before if they haven&apos;t.</T>
          </p>
        </div>
      </Card>

      {error && <Alert>{error}</Alert>}
      <Button type="submit" disabled={busy}>
        {busy ? "Issuing…" : "Issue prescription"}
      </Button>
    </form>
  );
}

function knownPerson(
  birth: string | null | undefined,
  gender: string | null | undefined,
  t: (text: string, vars?: Record<string, string | number>) => string,
): { age?: string; gender?: string } {
  const age = ageYears(birth);
  return { age: age == null ? undefined : t("{n} years", { n: age }), gender: gender ?? undefined };
}
