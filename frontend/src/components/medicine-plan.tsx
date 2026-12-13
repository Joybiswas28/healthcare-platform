"use client";

import Link from "next/link";
import { useEffect, useState, type FormEvent } from "react";
import { api, errorMessage, type MedicinePlan, type MedicinePlanDraft } from "@/lib/api/client";
import { clock, prettyDate, todayInDhaka } from "@/lib/format";
import { T } from "./t";
import { Alert, Badge, Button, ButtonLink, Card, Spinner } from "./ui";
import { useLang, useT } from "./use-lang";

// Medicine reminders: set them up from a prescription, then tick off doses.

const SLOTS = ["morning", "noon", "night"] as const;
type Slot = (typeof SLOTS)[number];
const SLOT_LABEL: Record<Slot, string> = { morning: "Morning", noon: "Noon", night: "Night" };
const AMOUNTS = ["", "½", "1", "1½", "2", "2½", "3", "4"];

type Row = {
  index: number;
  name: string;
  strength: string;
  written: string; // the dosage and duration as the doctor wrote them
  understood: boolean;
  include: boolean;
  morning: string;
  noon: string;
  night: string;
  days: string;
};

function rowsFrom(draft: MedicinePlanDraft, plan: MedicinePlan | null): Row[] {
  const saved = new Map((plan?.items ?? []).map((it) => [it.index, it]));
  return (draft.items ?? []).map((d) => {
    const s = saved.get(d.index ?? -1);
    const src = s ?? d;
    return {
      index: d.index ?? 0,
      name: d.name ?? "",
      strength: d.strength ?? "",
      written: [d.dosage, d.duration].filter(Boolean).join(" · "),
      understood: !!d.understood,
      include: plan ? !!s : !!d.understood,
      morning: src.morning ?? "",
      noon: src.noon ?? "",
      night: src.night ?? "",
      days: src.days ? String(src.days) : "",
    };
  });
}

// On a prescription: the reminders that are on, or a button to set them up.
export function PlanSetup({ prescriptionID }: { prescriptionID: string }) {
  const t = useT();
  const [plan, setPlan] = useState<MedicinePlan | null>(null);
  const [draft, setDraft] = useState<MedicinePlanDraft | null>(null);
  const [editing, setEditing] = useState(false);
  const [error, setError] = useState("");

  useEffect(() => {
    api
      .GET("/api/v1/prescriptions/{prescriptionID}/medicine-plan", { params: { path: { prescriptionID } } })
      .then(({ data, error }) => {
        if (data) {
          setPlan(data.plan ?? null);
          setDraft(data.draft ?? null);
        } else setError(errorMessage(error));
      });
  }, [prescriptionID]);

  async function stop() {
    if (!plan?.id || !confirm(t("Stop the medicine reminders?"))) return;
    const { error, response } = await api.DELETE("/api/v1/medicine-plans/{planID}", { params: { path: { planID: plan.id } } });
    if (response.ok) setPlan(null);
    else setError(errorMessage(error));
  }

  if (error) return <Alert>{error}</Alert>;
  if (!draft) return null;

  if (editing) {
    return (
      <PlanEditor
        prescriptionID={prescriptionID}
        draft={draft}
        plan={plan}
        onSaved={(p) => {
          setPlan(p);
          setEditing(false);
        }}
        onCancel={() => setEditing(false)}
      />
    );
  }

  if (plan) {
    return (
      <Card className="border-teal-200 bg-teal-50/40">
        <p className="font-semibold text-slate-900">
          ⏰ <T>Medicine reminders are on</T>
        </p>
        <p className="mt-1 text-sm text-slate-700">
          {SLOTS.map((s) => clock(plan.times?.[s])).join(" · ")} ·{" "}
          {t("until {date}", { date: prettyDate(plan.end_date) })}
          {plan.sms ? ` · ${t("SMS too")}` : ""}
        </p>
        <div className="mt-3 flex flex-wrap gap-2">
          <ButtonLink href="/medicine-reminders">Today&apos;s medicines</ButtonLink>
          <Button variant="secondary" onClick={() => setEditing(true)}>
            Change
          </Button>
          <Button variant="secondary" onClick={stop}>
            Stop
          </Button>
        </div>
      </Card>
    );
  }

  return (
    <Card>
      <p className="font-semibold text-slate-900">
        ⏰ <T>Get reminded to take these medicines</T>
      </p>
      <p className="mt-1 text-sm text-slate-600">
        <T>We read the times from the prescription. Check them, and we will remind you in the app when it is time.</T>
      </p>
      <Button className="mt-3" onClick={() => setEditing(true)}>
        Set up reminders
      </Button>
    </Card>
  );
}

function PlanEditor({
  prescriptionID,
  draft,
  plan,
  onSaved,
  onCancel,
}: {
  prescriptionID: string;
  draft: MedicinePlanDraft;
  plan: MedicinePlan | null;
  onSaved: (p: MedicinePlan) => void;
  onCancel: () => void;
}) {
  const t = useT();
  const [rows, setRows] = useState<Row[]>(() => rowsFrom(draft, plan));
  const [times, setTimes] = useState({
    morning: plan?.times?.morning ?? draft.times?.morning ?? "08:00",
    noon: plan?.times?.noon ?? draft.times?.noon ?? "14:00",
    night: plan?.times?.night ?? draft.times?.night ?? "21:00",
  });
  const [start, setStart] = useState(plan?.start_date ?? draft.start_date ?? todayInDhaka());
  const [sms, setSms] = useState(plan?.sms ?? false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  function update(i: number, change: Partial<Row>) {
    setRows((prev) => prev.map((r, j) => (j === i ? { ...r, ...change } : r)));
  }

  async function save(e: FormEvent) {
    e.preventDefault();
    setError("");
    const chosen = rows.filter((r) => r.include);
    if (chosen.length === 0) {
      setError(t("Choose at least one medicine."));
      return;
    }
    for (const r of chosen) {
      if (!r.morning && !r.noon && !r.night) {
        setError(t("{name}: choose at least one time of day.", { name: r.name }));
        return;
      }
      if (!(Number(r.days) >= 1)) {
        setError(t("{name}: how many days?", { name: r.name }));
        return;
      }
    }
    setBusy(true);
    const { data, error } = await api.PUT("/api/v1/prescriptions/{prescriptionID}/medicine-plan", {
      params: { path: { prescriptionID } },
      body: {
        start_date: start,
        times,
        sms,
        items: chosen.map((r) => ({ index: r.index, morning: r.morning, noon: r.noon, night: r.night, days: Number(r.days) })),
      },
    });
    setBusy(false);
    if (data) onSaved(data);
    else setError(errorMessage(error));
  }

  const input = "rounded-lg border border-slate-300 bg-surface px-2 py-1.5 text-sm outline-none focus:border-teal-600";

  return (
    <Card>
      <form onSubmit={save} className="space-y-4">
        <p className="font-semibold text-slate-900">
          ⏰ <T>Medicine reminders</T>
        </p>

        <div className="flex flex-wrap gap-3 text-sm">
          <label>
            <span className="mb-1 block font-medium text-slate-700"><T>Start on</T></span>
            <input type="date" value={start} onChange={(e) => setStart(e.target.value)} required className={input} />
          </label>
          {SLOTS.map((s) => (
            <label key={s}>
              <span className="mb-1 block font-medium text-slate-700"><T>{SLOT_LABEL[s]}</T></span>
              <input
                type="time"
                value={times[s]}
                onChange={(e) => setTimes((prev) => ({ ...prev, [s]: e.target.value }))}
                required
                className={input}
              />
            </label>
          ))}
        </div>

        <div className="space-y-3">
          {rows.map((r, i) => (
            <div key={r.index} className={`rounded-lg border p-3 ${r.include ? "border-teal-200" : "border-slate-200 opacity-70"}`}>
              <label className="flex items-start gap-2">
                <input type="checkbox" checked={r.include} onChange={(e) => update(i, { include: e.target.checked })} className="mt-1" />
                <span>
                  <span className="font-medium text-slate-900">
                    {r.name} {r.strength}
                  </span>
                  <span className="block text-xs text-slate-500">
                    {t("Written: {text}", { text: r.written || "—" })}
                    {!r.understood && r.include && ` · ${t("choose the times yourself")}`}
                  </span>
                </span>
              </label>
              {r.include && (
                <div className="mt-2 flex flex-wrap items-end gap-2 pl-6 text-sm">
                  {SLOTS.map((s) => (
                    <label key={s}>
                      <span className="mb-1 block text-xs text-slate-600"><T>{SLOT_LABEL[s]}</T></span>
                      <select value={r[s]} onChange={(e) => update(i, { [s]: e.target.value })} className={input}>
                        {(AMOUNTS.includes(r[s]) ? AMOUNTS : [...AMOUNTS, r[s]]).map((a) => (
                          <option key={a} value={a}>
                            {a || "—"}
                          </option>
                        ))}
                      </select>
                    </label>
                  ))}
                  <label>
                    <span className="mb-1 block text-xs text-slate-600"><T>Days</T></span>
                    <input
                      type="number"
                      min={1}
                      max={365}
                      value={r.days}
                      onChange={(e) => update(i, { days: e.target.value })}
                      className={`${input} w-20`}
                    />
                  </label>
                </div>
              )}
            </div>
          ))}
        </div>

        <label className="flex items-start gap-2 text-sm text-slate-700">
          <input type="checkbox" checked={sms} onChange={(e) => setSms(e.target.checked)} className="mt-1" />
          <span>
            <T>Also send an SMS at each time</T>
            <span className="block text-xs text-slate-500"><T>Useful for someone who doesn&apos;t open the app often.</T></span>
          </span>
        </label>

        {error && <Alert>{error}</Alert>}
        <div className="flex gap-2">
          <Button type="submit" disabled={busy}>
            {busy ? "Saving…" : "Save reminders"}
          </Button>
          <Button type="button" variant="secondary" onClick={onCancel}>
            Cancel
          </Button>
        </div>
      </form>
    </Card>
  );
}

// Today's doses of every running plan, to tick off.
export function TodaysMedicines() {
  const t = useT();
  const lang = useLang();
  const [plans, setPlans] = useState<MedicinePlan[] | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState("");

  useEffect(() => {
    api.GET("/api/v1/medicine-plans").then(({ data, error }) => {
      if (data) setPlans(data.plans ?? []);
      else setError(errorMessage(error));
    });
  }, []);

  async function mark(plan: MedicinePlan, index: number, slot: string, taken: boolean) {
    const key = `${plan.id}/${index}/${slot}`;
    setBusy(key);
    setError("");
    const { data, error } = await api.POST("/api/v1/medicine-plans/{planID}/doses", {
      params: { path: { planID: plan.id ?? "" } },
      body: { index, date: todayInDhaka(), slot: slot as Slot, taken },
    });
    setBusy("");
    if (data) setPlans((prev) => prev?.map((p) => (p.id === data.id ? data : p)) ?? null);
    else setError(errorMessage(error));
  }

  if (plans === null) return error ? <Alert>{error}</Alert> : <Spinner />;
  if (plans.length === 0) {
    return (
      <Card>
        <p className="text-slate-700"><T>No medicine reminders yet.</T></p>
        <p className="mt-1 text-sm text-slate-600">
          <T>Open a prescription and press “Set up reminders”.</T>
        </p>
        <ButtonLink href="/prescriptions" className="mt-4">
          My prescriptions
        </ButtonLink>
      </Card>
    );
  }

  return (
    <div className="space-y-4">
      {error && <Alert>{error}</Alert>}
      {plans.map((p) => (
        <Card key={p.id}>
          <div className="flex flex-wrap items-start justify-between gap-2">
            <div>
              <p className="font-semibold text-slate-900">{t("For {name}", { name: p.for_name ?? "" })}</p>
              <p className="text-sm text-slate-600">
                {p.doctor_name} · {t("until {date}", { date: prettyDate(p.end_date) })}
              </p>
            </div>
            {(p.due_so_far ?? 0) > 0 && (
              <Badge tone={(p.taken_so_far ?? 0) >= (p.due_so_far ?? 0) ? "teal" : "amber"}>
                {t("{taken} of {due} doses taken", { taken: p.taken_so_far ?? 0, due: p.due_so_far ?? 0 })}
              </Badge>
            )}
          </div>

          {(p.today ?? []).length === 0 ? (
            <p className="mt-3 text-sm text-slate-600"><T>Nothing to take today.</T></p>
          ) : (
            <div className="mt-3 space-y-3">
              {(p.today ?? []).map((sd) => (
                <div key={sd.slot} className="rounded-lg bg-slate-50 p-3">
                  <p className="text-xs font-medium uppercase tracking-wide text-slate-500">
                    {/* A Bangla time already says the time of day ("সকাল ৮:০০"). */}
                    {lang === "bn" ? clock(sd.time) : `${SLOT_LABEL[sd.slot as Slot] ?? sd.slot} · ${clock(sd.time)}`}
                  </p>
                  <ul className="mt-2 space-y-2">
                    {(sd.doses ?? []).map((d) => {
                      const key = `${p.id}/${d.index}/${sd.slot}`;
                      return (
                        <li key={key} className="flex flex-wrap items-center justify-between gap-2">
                          <span className={`text-sm ${d.taken ? "text-slate-500 line-through" : "text-slate-900"}`}>
                            {d.name} {d.strength} · <span className="font-semibold">{d.amount}</span>
                          </span>
                          <Button
                            variant={d.taken ? "secondary" : "primary"}
                            onClick={() => mark(p, d.index ?? 0, sd.slot ?? "", !d.taken)}
                            disabled={busy === key}
                            aria-pressed={!!d.taken}
                          >
                            {d.taken ? "✓ Taken" : "Mark taken"}
                          </Button>
                        </li>
                      );
                    })}
                  </ul>
                </div>
              ))}
            </div>
          )}
          <p className="mt-3 text-sm">
            <Link href={`/prescriptions/${p.prescription_id}`} className="font-medium text-teal-800 hover:underline">
              <T>Prescription and reminder settings</T>
            </Link>
          </p>
        </Card>
      ))}
    </div>
  );
}
