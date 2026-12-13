"use client";

import { TodaysMedicines } from "@/components/medicine-plan";
import { RequireAuth } from "@/components/require-auth";
import { T } from "@/components/t";
import { Container } from "@/components/ui";

export default function MedicineRemindersPage() {
  return (
    <Container className="max-w-3xl py-8">
      <h1 className="mb-2 text-2xl font-semibold text-slate-900">
        <T>Medicine reminders</T>
      </h1>
      <p className="mb-6 text-sm text-slate-600">
        <T>Today&apos;s medicines from your prescriptions. Tick each one off when you take it.</T>
      </p>
      <RequireAuth>
        {(user) =>
          user.role === "patient" ? (
            <TodaysMedicines />
          ) : (
            <p className="text-sm text-slate-600">
              <T>Only patient accounts have medicine reminders.</T>
            </p>
          )
        }
      </RequireAuth>
    </Container>
  );
}
