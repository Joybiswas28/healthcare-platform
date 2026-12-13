"use client";

import { RequireAuth } from "@/components/require-auth";
import { T } from "@/components/t";
import { Container } from "@/components/ui";
import { HealthLog } from "@/components/vitals";

export default function HealthPage() {
  return (
    <Container className="max-w-3xl py-8">
      <h1 className="mb-2 text-2xl font-semibold text-slate-900">
        <T>Health tracking</T>
      </h1>
      <p className="mb-6 text-sm text-slate-600">
        <T>Log blood pressure, sugar, weight and pulse, see how they change, and share them with your doctor before a visit.</T>
      </p>
      <RequireAuth>
        {(user) =>
          user.role === "patient" ? (
            <HealthLog me={user.name ?? ""} />
          ) : (
            <p className="text-sm text-slate-600">
              <T>Only patient accounts keep a health log.</T>
            </p>
          )
        }
      </RequireAuth>
    </Container>
  );
}
