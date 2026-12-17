// Parse dates as YYYY-MM-DD prefixes, never via Date, which shifts across
// midnight in non-UTC zones.

import type {
  CategoryBreakdown,
  Expense,
  Insights,
  YearInsights,
} from "../types";
import { MONTH_NAMES } from "../dates";

type YMD = { year: number; month: number; day: number };

function parseYMD(iso: string): YMD | null {
  if (!iso || iso.length < 10) return null;
  const y = parseInt(iso.slice(0, 4), 10);
  const m = parseInt(iso.slice(5, 7), 10);
  const d = parseInt(iso.slice(8, 10), 10);
  if (!Number.isFinite(y) || !Number.isFinite(m) || !Number.isFinite(d)) {
    return null;
  }
  return { year: y, month: m, day: d };
}

// Day 0 of the 0-based month index is the last day of the 1-based `month`.
function daysInMonth(year: number, month: number): number {
  return new Date(Date.UTC(year, month, 0)).getUTCDate();
}

function spendingTotals() {
  const categories = new Map<string, CategoryBreakdown>();
  let total = 0;
  return {
    add({ amount, category }: Expense) {
      total += amount;
      const entry = categories.get(category) ?? { category, total: 0, count: 0, percentage: 0 };
      entry.total += amount;
      entry.count++;
      categories.set(category, entry);
    },
    summary(divisor: number, previous: number, current = total) {
      const change = previous > 0 ? ((current - previous) / previous) * 100 : 0;
      return {
        total,
        averageSpending: total / divisor,
        percentageChange: Math.abs(change),
        hasChange: previous > 0,
        isIncrease: change > 0,
        categories: [...categories.values()]
          .map((c) => ({ ...c, percentage: total > 0 ? (c.total / total) * 100 : 0 }))
          .sort((a, b) => b.total - a.total),
      };
    },
  };
}

export function deriveInsights(
  expenses: Expense[],
  year: number,
  month: number,
  now: Date,
): Insights {
  const isCurrentPeriod =
    year === now.getFullYear() && month === now.getMonth() + 1;
  const days = daysInMonth(year, month);
  const todayDay = now.getDate();

  const prevYear = month === 1 ? year - 1 : year;
  const prevMonth = month === 1 ? 12 : month - 1;
  const cutoff = isCurrentPeriod
    ? Math.min(todayDay, daysInMonth(prevYear, prevMonth))
    : 31;

  const totals = spendingTotals();
  let current = 0;
  let previous = 0;
  for (const e of expenses) {
    const date = parseYMD(e.date);
    if (!date) continue;
    if (date.year === year && date.month === month) {
      totals.add(e);
      if (date.day <= cutoff) current += e.amount;
    } else if (date.year === prevYear && date.month === prevMonth && date.day <= cutoff) {
      previous += e.amount;
    }
  }

  return {
    ...totals.summary(isCurrentPeriod ? todayDay : days, previous, current),
    year,
    monthName: MONTH_NAMES[month - 1] ?? "",
    isCurrentPeriod,
    prevYear,
    prevMonth,
  };
}

export function deriveYearInsights(
  expenses: Expense[],
  year: number,
  now: Date,
): YearInsights {
  const isCurrentYear = year === now.getFullYear();
  const elapsedMonths = isCurrentYear ? now.getMonth() + 1 : 12;

  const series = new Array<number>(12).fill(0);
  const totals = spendingTotals();
  const prevYear = year - 1;
  let previous = 0;
  for (const e of expenses) {
    const date = parseYMD(e.date);
    if (!date) continue;
    if (date.year === year) {
      totals.add(e);
      if (date.month >= 1 && date.month <= 12) series[date.month - 1] += e.amount;
    } else if (date.year === prevYear && (
      !isCurrentYear || date.month < elapsedMonths ||
      (date.month === elapsedMonths && date.day <= now.getDate())
    )) {
      previous += e.amount;
    }
  }

  return {
    ...totals.summary(elapsedMonths, previous),
    year,
    series,
    elapsedMonths,
    isCurrentYear,
    prevYear,
  };
}
