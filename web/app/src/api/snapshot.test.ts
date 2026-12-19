import { afterEach, describe, expect, it, vi } from "vitest";
import { readSnapshot, saveSnapshot } from "./snapshot";

const time = "2026-12-17T10:00:00.123456789Z";
const row = { id: 1, amount: 10, category: "Other", description: "", date: time, updated_at: time };
const page = { items: [row], serverTime: time, generation: "a".repeat(32) };

function storage() {
  let entry: Response | undefined;
  const cache = {
    match: vi.fn(async () => entry?.clone()),
    put: vi.fn(async (_key: string, value: Response) => { entry = value; }),
  };
  vi.stubGlobal("caches", { open: vi.fn(async () => cache) });
  return cache;
}

afterEach(() => vi.unstubAllGlobals());

describe("ledger snapshots", () => {
  it("persists rows and cursor together in save order", async () => {
    storage();
    expect(await readSnapshot()).toBeUndefined();
    const next = { ...page, baseGeneration: page.generation, generation: "b".repeat(32), items: [] };
    await Promise.all([saveSnapshot(page), saveSnapshot(next)]);
    expect(await readSnapshot()).toEqual(next);
    await saveSnapshot(page);
    expect(await readSnapshot()).toEqual(page);
  });

  it("accepts legacy timestamps with an explicit UTC offset", async () => {
    storage();
    const legacy = { ...page, items: [{ ...row, date: "2024-01-03T08:30:00+02:00" }] };
    await saveSnapshot(legacy);
    expect(await readSnapshot()).toEqual(legacy);
  });

  it.each([
    page,
    { ...page, version: 2 },
    { ...page, version: 1, generation: "" },
    { ...page, version: 1, baseGeneration: "" },
    { ...page, version: 1, generation: "invalid" },
    { ...page, version: 1, serverTime: "invalid" },
    { ...page, version: 1, items: [null] },
    { ...page, version: 1, items: [{ ...row, amount: "10" }] },
  ])("ignores incompatible or malformed snapshots", async (stored) => {
    const cache = storage();
    cache.match.mockResolvedValueOnce(Response.json(stored));
    expect(await readSnapshot()).toBeUndefined();
  });

  it("recovers from unavailable storage and quota failures", async () => {
    vi.stubGlobal("caches", undefined);
    expect(await readSnapshot()).toBeUndefined();
    await saveSnapshot(page);
    const cache = storage();
    cache.put.mockRejectedValueOnce(new Error("quota"));
    await saveSnapshot(page);
    await saveSnapshot(page);
    expect(await readSnapshot()).toEqual(page);
  });
});
