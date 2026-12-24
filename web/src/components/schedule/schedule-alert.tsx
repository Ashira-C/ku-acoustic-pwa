"use client";

import { useEffect, useState } from "react";

import { ScheduleIssues } from "@/components/schedule/schedule-issues";
import { getWeekStatus, type WeekStatus } from "@/lib/schedule";

/**
 * Home page, management team only: this week's schedule failed or has
 * problems, so the team learns it on Monday morning without opening every
 * event. Shows nothing when all is well or the status cannot be loaded
 * (Event Detail shows the same status and its errors).
 */
export function ScheduleAlert() {
  const [status, setStatus] = useState<WeekStatus | null>(null);

  useEffect(() => {
    let stale = false;
    getWeekStatus()
      .then((s) => {
        if (!stale) setStatus(s);
      })
      .catch(() => {});
    return () => {
      stale = true;
    };
  }, []);

  if (!status || status.state === "NOT_LOCKED") return null;
  return <ScheduleIssues status={status} />;
}
