import type { Expense, ExpensePage } from "../types";

const version = 1;
const cacheName = "api-expenses";
const url = "/api/expenses";

function isTime(value: unknown): boolean {
  return typeof value === "string" &&
    /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(\.\d{1,9})?(Z|[+-]\d\d:\d\d)$/.test(value) &&
    Number.isFinite(Date.parse(value.replace(/\.\d+/, "")));
}

function isGeneration(value: unknown): boolean {
  return typeof value === "string" && /^[0-9a-f]{32}$/.test(value);
}

function validRow(row: Expense): boolean {
  return Number.isSafeInteger(row?.id) && row.id > 0 &&
    Number.isFinite(row.amount) && row.amount > 0 &&
    typeof row.description === "string" && typeof row.category === "string" &&
    (row.user_id == null || Number.isSafeInteger(row.user_id)) &&
    isTime(row.date) && isTime(row.updated_at);
}

export async function readSnapshot(): Promise<ExpensePage | undefined> {
  try {
    const cache = await caches.open(cacheName);
    const response = await cache.match(url);
    const page = await response?.json();
    if (page?.version !== version || !isTime(page.serverTime) ||
        !isGeneration(page.generation) ||
        (page.baseGeneration !== undefined && !isGeneration(page.baseGeneration)) ||
        !Array.isArray(page.items) || !page.items.every(validRow)) return;
    const { items, generation, baseGeneration, serverTime } = page;
    return { items, generation, baseGeneration, serverTime };
  } catch {
    // Cache Storage can be unavailable in private browsing.
  }
}

let pending = Promise.resolve();

export function saveSnapshot(page: ExpensePage): Promise<void> {
  pending = pending.then(async () => {
    const cache = await caches.open(cacheName);
    await cache.put(url, new Response(JSON.stringify({ ...page, version }), {
      headers: { "Content-Type": "application/json" },
    }));
  }).catch(() => {
    // Cache quota failures must not block online use.
  });
  return pending;
}
