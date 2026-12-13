"use client";

import Link from "next/link";
import { useEffect, useState } from "react";
import { T } from "@/components/t";
import { Badge, ButtonLink, Card } from "@/components/ui";
import { useT } from "@/components/use-lang";
import { api, type Prescription } from "@/lib/api/client";
import { prettyDate, todayInDhaka } from "@/lib/format";

// The doctor's page, set up to book the follow-up: the same family member and
// the first session on or after the date.
export function followUpHref(rx: Prescription): string {
  const q = new URLSearchParams({ around: rx.follow_up_date ?? "" });
  if (rx.family_member_id) q.set("for", rx.family_member_id);
  return `/doctors/${rx.doctor_id}?${q}`;
}

// When the follow-up is, in words: "today", "in 3 days", "4 days ago".
function when(date: string, t: ReturnType<typeof useT>): string {
  const days = Math.round((Date.parse(date) - Date.parse(todayInDhaka())) / 86_400_000);
  if (days === 0) return t("today");
  if (days === 1) return t("tomorrow");
  if (days > 1) return t("in {n} days", { n: days });
  if (days === -1) return t("yesterday");
  return t("{n} days ago", { n: -days });
}

// Follow-ups doctors asked for, from a week ago on. Hidden when there are none.
export function FollowUps() {
  const t = useT();
  const [items, setItems] = useState<Prescription[]>([]);

  useEffect(() => {
    api.GET("/api/v1/follow-ups").then(({ data }) => setItems(data?.prescriptions ?? []));
  }, []);

  if (items.length === 0) return null;

  return (
    <Card className="space-y-3">
      <h2 className="font-semibold text-slate-900">
        <T>Follow-up visits</T>
      </h2>
      <ul className="divide-y divide-slate-100">
        {items.map((rx) => (
          <li key={rx.id} className="flex flex-wrap items-center justify-between gap-3 py-3 first:pt-0 last:pb-0">
            <div className="text-sm">
              <p className="font-medium text-slate-900">
                {rx.doctor_name}
                {rx.family_member_id ? ` · ${t("For {name}", { name: rx.patient_name ?? "" })}` : ""}
              </p>
              <p className="text-slate-600">
                {prettyDate(rx.follow_up_date ?? undefined)} ({when(rx.follow_up_date ?? "", t)}) ·{" "}
                <Link href={`/prescriptions/${rx.id}`} className="text-teal-800 hover:underline">
                  <T>Prescription</T>
                </Link>
              </p>
            </div>
            {rx.follow_up_booked ? (
              <Badge tone="teal">Booked</Badge>
            ) : (
              <ButtonLink href={followUpHref(rx)} variant="secondary">
                Book follow-up
              </ButtonLink>
            )}
          </li>
        ))}
      </ul>
    </Card>
  );
}
