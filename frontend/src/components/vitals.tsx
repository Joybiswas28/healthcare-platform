"use client";

import { useEffect, useMemo, useRef, useState, type FormEvent } from "react";
import { PersonPicker, useFamily } from "@/components/family";
import { T } from "@/components/t";
import { Alert, Badge, Button, Card, Field, Select, Spinner } from "@/components/ui";
import { useLang, useT } from "@/components/use-lang";
import { api, errorMessage, type Schemas } from "@/lib/api/client";
import { dateTime } from "@/lib/format";
import { bnDigits, type Lang } from "@/lib/i18n";

export type Reading = Schemas["VitalReading"];
type Kind = NonNullable<Reading["kind"]>;
type SharedVitals = Schemas["SharedVitals"];

export const KINDS: { kind: Kind; label: string; unit: string }[] = [
  { kind: "bp", label: "Blood pressure", unit: "mmHg" },
  { kind: "sugar", label: "Blood sugar", unit: "mmol/L" },
  { kind: "weight", label: "Weight", unit: "kg" },
  { kind: "pulse", label: "Pulse", unit: "/min" },
];

const SUGAR_CONTEXT: Record<string, string> = { fasting: "Fasting", after_meal: "After a meal", random: "Random" };

// Guide lines drawn on the chart, the same thresholds the server uses for the
// low/normal/high guide.
const GUIDES: Record<Kind, { label: string; value: number }[]> = {
  bp: [
    { label: "High from {n}", value: 140 },
    { label: "High from {n}", value: 90 },
  ],
  sugar: [
    { label: "Low under {n}", value: 3.9 },
    { label: "High from {n} after a meal", value: 11.1 },
  ],
  weight: [],
  pulse: [
    { label: "Low under {n}", value: 50 },
    { label: "High over {n}", value: 100 },
  ],
};

function num(v: number | null | undefined, lang: Lang): string {
  if (v == null) return "";
  const s = String(v);
  return lang === "bn" ? bnDigits(s) : s;
}

// "150/95 mmHg", "6.2 mmol/L", "70.3 kg", "72 /min"
export function readingText(r: Reading, lang: Lang): string {
  const unit = KINDS.find((k) => k.kind === r.kind)?.unit ?? "";
  const v = r.kind === "bp" ? `${num(r.value, lang)}/${num(r.value2, lang)}` : num(r.value, lang);
  return `${v} ${unit}`;
}

function LevelBadge({ level }: { level: Reading["level"] }) {
  if (!level) return null;
  if (level === "high") return <Badge tone="red">↑ High</Badge>;
  if (level === "low") return <Badge tone="amber">↓ Low</Badge>;
  return <Badge tone="teal">Normal</Badge>;
}

// ---------------------------------------------------------------- chart

const H = 220;
const M = { top: 14, right: 74, bottom: 26, left: 40 };

// About four round-numbered ticks covering lo..hi.
function ticks(lo: number, hi: number): number[] {
  const raw = (hi - lo) / 4 || 1;
  const mag = 10 ** Math.floor(Math.log10(raw));
  const step = [1, 2, 2.5, 5, 10].map((m) => m * mag).find((s) => s >= raw) ?? raw;
  const out: number[] = [];
  for (let v = Math.ceil(lo / step) * step; v <= hi + 1e-9; v += step) out.push(Math.round(v * 100) / 100);
  return out;
}

function shortDate(t: number, lang: Lang): string {
  return new Date(t).toLocaleDateString(lang === "bn" ? "bn-BD" : "en-GB", { day: "numeric", month: "short", timeZone: "Asia/Dhaka" });
}

// A line chart of one kind over time: systolic and diastolic for blood
// pressure, one line otherwise, with dashed guide lines. Hovering (or
// tapping) shows the nearest reading.
export function VitalsChart({ kind, readings }: { kind: Kind; readings: Reading[] }) {
  const lang = useLang();
  const t = useT();
  const box = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(600);
  const [hover, setHover] = useState<number | null>(null);

  useEffect(() => {
    const el = box.current;
    if (!el) return;
    const ro = new ResizeObserver(([e]) => setWidth(Math.max(280, Math.round(e.contentRect.width))));
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  const points = useMemo(
    () =>
      readings
        .filter((r) => r.kind === kind && r.measured_at)
        .map((r) => ({ r, t: Date.parse(r.measured_at!) }))
        .sort((a, b) => a.t - b.t),
    [readings, kind],
  );
  if (points.length === 0) return null;

  const series = kind === "bp" ? (["value", "value2"] as const) : (["value"] as const);
  const names = kind === "bp" ? ["Systolic", "Diastolic"] : [];
  const guides = GUIDES[kind];
  const values = points.flatMap((p) => series.map((k) => p.r[k] ?? 0));
  let lo = Math.min(...values, ...guides.map((g) => g.value));
  let hi = Math.max(...values, ...guides.map((g) => g.value));
  const pad = (hi - lo) * 0.12 || Math.max(1, hi * 0.05);
  lo = Math.max(0, lo - pad);
  hi += pad;
  const t0 = points[0].t;
  const t1 = points[points.length - 1].t;
  const plotW = width - M.left - M.right;
  const plotH = H - M.top - M.bottom;
  const x = (tm: number) => (t1 === t0 ? M.left + plotW / 2 : M.left + ((tm - t0) / (t1 - t0)) * plotW);
  const y = (v: number) => M.top + (1 - (v - lo) / (hi - lo)) * plotH;
  const strokes = ["stroke-series-1", "stroke-series-2"];
  const fills = ["fill-series-1", "fill-series-2"];

  function nearest(clientX: number) {
    const rect = box.current?.getBoundingClientRect();
    if (!rect) return;
    const px = clientX - rect.left;
    let best = 0;
    for (let i = 1; i < points.length; i++) if (Math.abs(x(points[i].t) - px) < Math.abs(x(points[best].t) - px)) best = i;
    setHover(best);
  }

  const last = points[points.length - 1];
  const hp = hover == null ? null : points[hover];
  const xTicks = t1 === t0 ? [t0] : [t0, (t0 + t1) / 2, t1];

  return (
    <div>
      {names.length > 0 && (
        <div className="mb-2 flex gap-4 text-xs text-slate-600">
          {names.map((n, i) => (
            <span key={n} className="flex items-center gap-1.5">
              <svg width="16" height="8" aria-hidden>
                <line x1="0" y1="4" x2="16" y2="4" className={strokes[i]} strokeWidth="2" strokeLinecap="round" />
              </svg>
              <T>{n}</T>
            </span>
          ))}
        </div>
      )}
      <div ref={box} className="relative" onPointerLeave={() => setHover(null)}>
        <svg width={width} height={H} role="img" aria-label={t(KINDS.find((k) => k.kind === kind)?.label ?? "")} className="block">
          {ticks(lo, hi).map((v) => (
            <g key={v}>
              <line x1={M.left} x2={M.left + plotW} y1={y(v)} y2={y(v)} className="stroke-slate-200" strokeWidth="1" />
              <text x={M.left - 6} y={y(v)} dy="0.32em" textAnchor="end" className="fill-slate-500 text-[11px]">
                {num(v, lang)}
              </text>
            </g>
          ))}
          {xTicks.map((tm, i) => (
            <text
              key={i}
              x={x(tm)}
              y={H - 6}
              textAnchor={xTicks.length === 1 ? "middle" : i === 0 ? "start" : i === xTicks.length - 1 ? "end" : "middle"}
              className="fill-slate-500 text-[11px]"
            >
              {shortDate(tm, lang)}
            </text>
          ))}
          {guides.map((g) => (
            <g key={g.value}>
              <line
                x1={M.left}
                x2={M.left + plotW}
                y1={y(g.value)}
                y2={y(g.value)}
                className="stroke-slate-500"
                strokeWidth="1.5"
                strokeDasharray="6 4"
              />
              {/* A halo in the surface colour keeps the label readable where a line crosses it. */}
              <text
                x={M.left + plotW - 4}
                y={y(g.value) - 4}
                textAnchor="end"
                className="fill-slate-600 stroke-surface text-[10px]"
                strokeWidth="3"
                paintOrder="stroke"
                strokeLinejoin="round"
              >
                {t(g.label, { n: g.value })}
              </text>
            </g>
          ))}
          {hp && <line x1={x(hp.t)} x2={x(hp.t)} y1={M.top} y2={M.top + plotH} className="stroke-slate-400" strokeWidth="1" />}
          {series.map((k, i) => (
            <g key={k}>
              {points.length > 1 && (
                <polyline
                  fill="none"
                  className={strokes[i]}
                  strokeWidth="2"
                  strokeLinejoin="round"
                  strokeLinecap="round"
                  points={points.map((p) => `${x(p.t)},${y(p.r[k] ?? 0)}`).join(" ")}
                />
              )}
              {points.map((p, j) => (
                <circle
                  key={p.r.id}
                  cx={x(p.t)}
                  cy={y(p.r[k] ?? 0)}
                  r={hover === j ? 5 : 4}
                  className={`${fills[i]} stroke-surface`}
                  strokeWidth="2"
                />
              ))}
              {names[i] && (
                <text x={x(last.t) + 10} y={y(last.r[k] ?? 0)} dy="0.32em" className="fill-slate-700 text-[11px]">
                  {t(names[i])}
                </text>
              )}
            </g>
          ))}
          <rect
            x={M.left - 8}
            y={0}
            width={plotW + 16}
            height={H}
            fill="transparent"
            onPointerMove={(e) => nearest(e.clientX)}
            onPointerDown={(e) => nearest(e.clientX)}
          />
        </svg>
        {hp && (
          <div
            className="pointer-events-none absolute top-0 z-10 rounded-lg border border-slate-200 bg-surface px-3 py-2 text-xs shadow-md"
            style={x(hp.t) > width / 2 ? { right: width - x(hp.t) + 8 } : { left: x(hp.t) + 8 }}
          >
            <p className="text-slate-500">{dateTime(hp.r.measured_at)}</p>
            <p className="font-semibold text-slate-900">{readingText(hp.r, lang)}</p>
            {hp.r.sugar_context && <p className="text-slate-600">{t(SUGAR_CONTEXT[hp.r.sugar_context])}</p>}
            {hp.r.level && <p className="text-slate-600">{t(hp.r.level === "high" ? "High" : hp.r.level === "low" ? "Low" : "Normal")}</p>}
          </div>
        )}
      </div>
    </div>
  );
}

// ---------------------------------------------------------------- lists

function ReadingRows({ readings, onDelete }: { readings: Reading[]; onDelete?: (r: Reading) => void }) {
  const lang = useLang();
  const t = useT();
  return (
    <ul className="divide-y divide-slate-100 text-sm">
      {readings.map((r) => (
        <li key={r.id} className="flex flex-wrap items-center justify-between gap-2 py-2">
          <div>
            <p className="font-medium text-slate-900">
              {readingText(r, lang)}
              {r.sugar_context && <span className="font-normal text-slate-600"> · {t(SUGAR_CONTEXT[r.sugar_context])}</span>}
            </p>
            <p className="text-xs text-slate-500">
              {dateTime(r.measured_at)}
              {r.note ? ` · ${r.note}` : ""}
            </p>
          </div>
          <div className="flex items-center gap-2">
            <LevelBadge level={r.level} />
            {onDelete && (
              <button type="button" onClick={() => onDelete(r)} className="rounded-lg px-2 py-1 text-xs text-red-700 hover:bg-red-50">
                <T>Delete</T>
              </button>
            )}
          </div>
        </li>
      ))}
    </ul>
  );
}

function KindTabs({ kind, onChange, counts }: { kind: Kind; onChange: (k: Kind) => void; counts?: Record<string, number> }) {
  const lang = useLang();
  return (
    <div className="flex flex-wrap gap-2" role="tablist">
      {KINDS.map((k) => (
        <button
          key={k.kind}
          type="button"
          role="tab"
          aria-selected={kind === k.kind}
          onClick={() => onChange(k.kind)}
          className={`rounded-full border px-3 py-1 text-sm ${
            kind === k.kind ? "border-teal-700 bg-teal-700 text-white" : "border-slate-300 bg-surface hover:border-teal-600"
          }`}
        >
          <T>{k.label}</T>
          {counts && counts[k.kind] ? <span className="ml-1 opacity-75">({num(counts[k.kind], lang)})</span> : null}
        </button>
      ))}
    </div>
  );
}

// Chart and readings of one kind at a time, for the patient's log and the
// doctor's view of a shared one.
function KindView({
  readings,
  onDelete,
  kind: shown,
  onKind,
}: {
  readings: Reading[];
  onDelete?: (r: Reading) => void;
  kind?: Kind;
  onKind?: (k: Kind) => void;
}) {
  const counts = useMemo(() => {
    const c: Record<string, number> = {};
    for (const r of readings) c[r.kind ?? ""] = (c[r.kind ?? ""] ?? 0) + 1;
    return c;
  }, [readings]);
  const [own, setOwn] = useState<Kind>(() => KINDS.find((k) => counts[k.kind])?.kind ?? "bp");
  const kind = shown ?? own;
  const setKind = onKind ?? setOwn;
  const mine = readings.filter((r) => r.kind === kind);
  return (
    <div className="space-y-4">
      <KindTabs kind={kind} onChange={setKind} counts={counts} />
      {mine.length === 0 ? (
        <p className="text-sm text-slate-500">
          <T>No readings in this period.</T>
        </p>
      ) : (
        <>
          <VitalsChart kind={kind} readings={mine} />
          <ReadingRows readings={mine} onDelete={onDelete} />
        </>
      )}
    </div>
  );
}

// ---------------------------------------------------------------- patient's log

const RANGES = [
  { days: 30, label: "30 days" },
  { days: 90, label: "3 months" },
  { days: 365, label: "1 year" },
];

export function HealthLog({ me }: { me: string }) {
  const t = useT();
  const family = useFamily();
  const [person, setPerson] = useState("");
  const [days, setDays] = useState(90);
  const [readings, setReadings] = useState<Reading[] | null>(null);
  const [error, setError] = useState("");
  const [version, setVersion] = useState(0);
  const [view, setView] = useState<Kind | undefined>(undefined);

  useEffect(() => {
    let cancelled = false;
    api.GET("/api/v1/vitals", { params: { query: { person: person || "self", days } } }).then(({ data, error }) => {
      if (cancelled) return;
      if (data) setReadings(data.readings ?? []);
      else setError(errorMessage(error));
    });
    return () => {
      cancelled = true;
    };
  }, [person, days, version]);

  async function remove(r: Reading) {
    if (!r.id || !confirm(t("Delete this reading?"))) return;
    const { error } = await api.DELETE("/api/v1/vitals/{readingID}", { params: { path: { readingID: r.id } } });
    if (error) setError(errorMessage(error));
    else setReadings((prev) => prev?.filter((x) => x.id !== r.id) ?? null);
  }

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        {family && family.length > 0 ? (
          <PersonPicker members={family} me={me} value={person} onChange={setPerson} />
        ) : (
          <span />
        )}
        <div className="flex gap-1" role="group" aria-label={t("Period")}>
          {RANGES.map((r) => (
            <button
              key={r.days}
              type="button"
              onClick={() => setDays(r.days)}
              aria-pressed={days === r.days}
              className={`rounded-lg border px-3 py-1 text-sm ${
                days === r.days ? "border-teal-700 bg-teal-50 text-teal-900" : "border-slate-300 bg-surface hover:border-teal-600"
              }`}
            >
              <T>{r.label}</T>
            </button>
          ))}
        </div>
      </div>

      <AddReading
        person={person}
        onAdded={(k) => {
          setView(k);
          setVersion((v) => v + 1);
        }}
      />

      {error && <Alert>{error}</Alert>}
      <Card>
        {readings == null ? (
          <Spinner />
        ) : (
          <KindView key={person} readings={readings} onDelete={remove} kind={view} onKind={setView} />
        )}
      </Card>
      <p className="text-xs text-slate-500">
        <T>Low, normal and high are a rough guide for adults, not a diagnosis. Ask your doctor what is right for you.</T>
      </p>
    </div>
  );
}

function AddReading({ person, onAdded }: { person: string; onAdded: (kind: Kind) => void }) {
  const [kind, setKind] = useState<Kind>("bp");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [saved, setSaved] = useState("");
  const lang = useLang();
  const t = useT();

  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const form = e.currentTarget;
    const f = new FormData(form);
    const n = (k: string) => Number(String(f.get(k) ?? "").replace(/[০-৯]/g, (d) => String("০১২৩৪৫৬৭৮৯".indexOf(d))));
    const when = String(f.get("measured_at") ?? "");
    setBusy(true);
    setError("");
    setSaved("");
    const { data, error } = await api.POST("/api/v1/vitals", {
      body: {
        kind,
        value: n("value"),
        value2: kind === "bp" ? n("value2") : undefined,
        sugar_context: kind === "sugar" ? (String(f.get("sugar_context")) as "fasting" | "after_meal" | "random") : undefined,
        // datetime-local is Dhaka wall-clock time.
        measured_at: when ? new Date(`${when}:00+06:00`).toISOString() : undefined,
        note: String(f.get("note") ?? "").trim() || undefined,
        family_member_id: person || undefined,
      },
    });
    setBusy(false);
    if (!data) {
      setError(errorMessage(error));
      return;
    }
    form.reset();
    setSaved(t("Saved: {reading}", { reading: readingText(data, lang) }));
    onAdded(kind);
  }

  return (
    <Card>
      <form onSubmit={submit} className="space-y-3">
        <h2 className="font-semibold text-slate-900">
          <T>Add a reading</T>
        </h2>
        <KindTabs kind={kind} onChange={setKind} />
        <div className="grid gap-3 sm:grid-cols-2">
          {kind === "bp" ? (
            <>
              <Field label="Systolic (upper, mmHg)" name="value" inputMode="numeric" required placeholder="120" />
              <Field label="Diastolic (lower, mmHg)" name="value2" inputMode="numeric" required placeholder="80" />
            </>
          ) : kind === "sugar" ? (
            <>
              <Field label="Blood sugar (mmol/L)" name="value" inputMode="decimal" required placeholder="5.6" />
              <Select label="When" name="sugar_context" defaultValue="fasting">
                {Object.entries(SUGAR_CONTEXT).map(([v, l]) => (
                  <option key={v} value={v}>
                    {t(l)}
                  </option>
                ))}
              </Select>
            </>
          ) : kind === "weight" ? (
            <Field label="Weight (kg)" name="value" inputMode="decimal" required placeholder="65" />
          ) : (
            <Field label="Pulse (beats a minute)" name="value" inputMode="numeric" required placeholder="72" />
          )}
          <Field label="Measured at (leave empty for now)" name="measured_at" type="datetime-local" />
          <Field label="Note (optional)" name="note" maxLength={300} placeholder={t("e.g. after a walk")} />
        </div>
        {kind === "sugar" && (
          <p className="text-xs text-slate-500">
            <T>Meters in Bangladesh show mmol/L. If yours shows mg/dL, divide by 18.</T>
          </p>
        )}
        {error && <Alert>{error}</Alert>}
        {saved && <Alert kind="success">{saved}</Alert>}
        <Button type="submit" disabled={busy}>
          {busy ? "Saving…" : "Save reading"}
        </Button>
      </form>
    </Card>
  );
}

// ---------------------------------------------------------------- sharing

type Visit = { kind: "appointment"; id: string } | { kind: "consultation"; id: string };

async function getShared(v: Visit) {
  return v.kind === "appointment"
    ? api.GET("/api/v1/appointments/{appointmentID}/vitals", { params: { path: { appointmentID: v.id } } })
    : api.GET("/api/v1/consultations/{consultationID}/vitals", { params: { path: { consultationID: v.id } } });
}

// The patient's switch: let this visit's doctor see the health log of the
// person the visit is for.
export function VitalsShare({ visit }: { visit: Visit }) {
  const t = useT();
  const [state, setState] = useState<SharedVitals | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  useEffect(() => {
    getShared(visit).then(({ data }) => setState(data ?? null));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [visit.kind, visit.id]);

  async function toggle() {
    if (!state) return;
    setBusy(true);
    setError("");
    const body = { shared: !state.shared };
    const { data, error } =
      visit.kind === "appointment"
        ? await api.PUT("/api/v1/appointments/{appointmentID}/vitals-share", { params: { path: { appointmentID: visit.id } }, body })
        : await api.PUT("/api/v1/consultations/{consultationID}/vitals-share", { params: { path: { consultationID: visit.id } }, body });
    setBusy(false);
    if (data) setState(data);
    else setError(errorMessage(error));
  }

  if (!state) return null;
  const count = state.readings?.length ?? 0;
  return (
    <div className="space-y-2 text-sm">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <p className="text-slate-700">
          {state.shared
            ? t("The doctor can see {name}'s BP, sugar, weight and pulse log.", { name: state.person_name ?? "" })
            : count > 0
              ? t("Share {name}'s BP, sugar, weight and pulse log ({n} readings in the last 6 months) with the doctor?", {
                  name: state.person_name ?? "",
                  n: count,
                })
              : t("No BP, sugar, weight or pulse readings for {name} yet.", { name: state.person_name ?? "" })}
        </p>
        {(state.shared || count > 0) && (
          <Button variant="secondary" onClick={toggle} disabled={busy}>
            {state.shared ? "Stop sharing" : "Share health log"}
          </Button>
        )}
      </div>
      {error && <Alert>{error}</Alert>}
    </div>
  );
}

// The doctor's view of a log shared with this visit; nothing until shared.
export function SharedVitalsView({ visit, open = false }: { visit: Visit; open?: boolean }) {
  const lang = useLang();
  const [state, setState] = useState<SharedVitals | null>(null);

  useEffect(() => {
    getShared(visit).then(({ data }) => setState(data ?? null));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [visit.kind, visit.id]);

  const readings = state?.readings ?? [];
  if (!state?.shared || readings.length === 0) return null;
  // The latest of each kind, for the summary line.
  const latest = KINDS.map((k) => readings.find((r) => r.kind === k.kind)).filter((r): r is Reading => !!r);

  return (
    <details open={open} className="mt-3 rounded-lg border border-slate-200 bg-surface p-3">
      <summary className="cursor-pointer text-sm font-medium text-slate-800">
        📈 <T vars={{ name: state.person_name ?? "" }}>{"{name}'s health log"}</T>
        <span className="ml-2 font-normal text-slate-600">{latest.map((r) => readingText(r, lang)).join(" · ")}</span>
      </summary>
      <div className="mt-3">
        <KindView readings={readings} />
        <p className="mt-2 text-xs text-slate-500">
          <T>Last 6 months, as logged by the patient.</T>
        </p>
      </div>
    </details>
  );
}
