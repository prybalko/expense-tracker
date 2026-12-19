// @vitest-environment jsdom
import { describe, it, expect, beforeEach, afterEach, vi } from "vitest";
import type { ReactNode } from "react";
import { renderHook, waitFor, act, cleanup } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { ApiError } from "../api/client";
import type { Expense, ExpensePage, ExpenseChanges } from "../types";

const api = vi.hoisted(() => ({
  listExpenses: vi.fn(),
  listChanges: vi.fn(),
  createExpense: vi.fn(),
  updateExpense: vi.fn(),
  deleteExpense: vi.fn(),
}));
vi.mock("../api/expenses", () => api);

import {
  expensesQueryKey,
  mergeChanges,
  useAllExpenses,
  useCreateExpense,
  useDeleteExpense,
} from "./useExpenses";

const T0 = "2026-11-12T10:00:00Z";
const T1 = "2026-11-12T10:01:00Z";
const T2 = "2026-11-12T10:02:00Z";
const T3 = "2026-11-12T10:03:00Z";

function row(id: number, userId: number, updatedAt: string): Expense {
  return {
    id,
    amount: 10,
    description: `row ${id}`,
    category: "Other",
    date: "2026-11-12T00:00:00Z",
    user_id: userId,
    updated_at: updatedAt,
  } as Expense;
}

function setup() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: 1 } } });
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={qc}>{children}</QueryClientProvider>
  );
  const hook = renderHook(
    () => ({
      list: useAllExpenses(),
      other: useAllExpenses(),
      remove: useDeleteExpense(),
      create: useCreateExpense(),
    }),
    { wrapper },
  );
  return { qc, hook };
}

describe("delta sync cursor", () => {
  beforeEach(() => {
    for (const fn of Object.values(api)) fn.mockReset();
    api.deleteExpense.mockResolvedValue({ updated: [], deletedIds: [1], generation: "deleted" });
    api.listExpenses.mockResolvedValue({ items: [], generation: "base", serverTime: T0 });
    api.listChanges.mockResolvedValue({ updated: [], deletedIds: [], generation: "new", serverTime: T3 });
  });
  afterEach(() => {
    cleanup();
    vi.useRealTimers();
  });

  it("an own write does not move the cursor past a peer's earlier row", async () => {
    const { qc, hook } = setup();
    await waitFor(() => expect(hook.result.current.list.isSuccess).toBe(true));

    api.createExpense.mockResolvedValue({ updated: [row(2, 1, T2)], deletedIds: [], generation: "saved" });
    await act(() => hook.result.current.create.mutateAsync({
      amount: 10, description: "mine", category: "Other",
    }));

    expect(api.listChanges).not.toHaveBeenCalled();
    expect(qc.getQueryData(expensesQueryKey)).toEqual({
      items: [row(2, 1, T2)], generation: "saved", baseGeneration: "base", serverTime: T0,
    });
    const peer = row(1, 2, T1);
    api.listChanges.mockImplementation(async ({ serverTime: since }: ExpensePage) => ({
      updated: since < T1 ? [peer] : [],
      deletedIds: [],
      generation: "new", serverTime: T3,
    }));
    await act(() => hook.result.current.list.refetch({ cancelRefetch: false }));
    expect(api.listChanges).toHaveBeenCalledWith(expect.objectContaining({ serverTime: T0, baseGeneration: "base", generation: "saved" }), expect.any(AbortSignal));
    expect(qc.getQueryData<ExpensePage>(expensesQueryKey)?.items.map((e) => e.id))
      .toEqual([2, 1]);
  });

  it("retries the full load when no cursor exists", async () => {
    api.listExpenses.mockRejectedValueOnce(new Error("unavailable"));
    const { hook } = setup();
    await waitFor(() => expect(hook.result.current.list.isError).toBe(true));
    await act(() => hook.result.current.list.refetch({ cancelRefetch: false }));
    expect(api.listExpenses).toHaveBeenCalledTimes(2);
    expect(api.listChanges).not.toHaveBeenCalled();
    await waitFor(() => expect(hook.result.current.list.isSuccess).toBe(true));
  });

  it("keeps the previous snapshot and cursor when a delta fails", async () => {
    const { hook, qc } = setup();
    await waitFor(() => expect(hook.result.current.list.isSuccess).toBe(true));
    api.listChanges.mockRejectedValueOnce(new Error("network lost"));
    await act(() => hook.result.current.list.refetch({ cancelRefetch: false }));
    expect(api.listChanges).toHaveBeenCalledTimes(1);
    expect(qc.getQueryData(expensesQueryKey)).toEqual({ items: [], generation: "base", serverTime: T0 });
    await act(() => hook.result.current.list.refetch({ cancelRefetch: false }));
    expect(api.listChanges).toHaveBeenLastCalledWith(expect.objectContaining({ serverTime: T0 }), expect.any(AbortSignal));
    expect(api.listExpenses).toHaveBeenCalledTimes(1);
    expect(qc.getQueryData(expensesQueryKey)).toEqual({ items: [], generation: "new", serverTime: T3 });
  });

  it("replaces a rejected snapshot once, then resumes deltas", async () => {
    api.listExpenses.mockResolvedValueOnce({ items: [row(8, 1, T0)], generation: "lost", serverTime: T2 });
    const { hook, qc } = setup();
    await waitFor(() => expect(hook.result.current.list.isSuccess).toBe(true));
    api.listChanges.mockRejectedValueOnce(new ApiError(412, "reset", null));
    await act(() => hook.result.current.list.refetch());
    expect(qc.getQueryData(expensesQueryKey)).toEqual({ items: [], generation: "base", serverTime: T0 });
    await act(() => hook.result.current.list.refetch());
    expect(api.listChanges).toHaveBeenLastCalledWith(
      { items: [], generation: "base", serverTime: T0 }, expect.any(AbortSignal),
    );
    expect(api.listExpenses).toHaveBeenCalledTimes(2);
  });

  it("retains the snapshot if recovery is interrupted", async () => {
    const { hook, qc } = setup();
    await waitFor(() => expect(hook.result.current.list.isSuccess).toBe(true));
    api.listChanges.mockRejectedValueOnce(new ApiError(412, "reset", null));
    api.listExpenses.mockRejectedValueOnce(new Error("network lost"));
    await act(() => hook.result.current.list.refetch());
    expect(qc.getQueryData(expensesQueryKey)).toEqual({ items: [], generation: "base", serverTime: T0 });
    expect(api.listExpenses).toHaveBeenCalledTimes(2);
  });

  it("shares one delta across overlapping resume and pull requests", async () => {
    const { hook, qc } = setup();
    await waitFor(() => expect(hook.result.current.list.isSuccess).toBe(true));
    let finish!: (value: ExpenseChanges) => void;
    api.listChanges.mockReturnValueOnce(new Promise((resolve) => { finish = resolve; }));
    await act(async () => {
      const first = hook.result.current.list.refetch({ cancelRefetch: false });
      const second = hook.result.current.other.refetch({ cancelRefetch: false });
      finish({ updated: [row(1, 1, T1)], deletedIds: [], generation: "second", serverTime: T2 });
      await Promise.all([first, second]);
    });
    expect(api.listChanges).toHaveBeenCalledTimes(1);
    expect(qc.getQueryData(expensesQueryKey)).toEqual({ items: [row(1, 1, T1)], generation: "second", serverTime: T2 });
  });

  it("discards a late delta after a confirmed deletion", async () => {
    const old = row(1, 1, T0);
    api.listExpenses.mockResolvedValueOnce({ items: [old], generation: "base", serverTime: T0 });
    const { hook, qc } = setup();
    await waitFor(() => expect(hook.result.current.list.isSuccess).toBe(true));
    let finish!: (value: ExpenseChanges) => void;
    api.listChanges.mockReturnValueOnce(new Promise((resolve) => { finish = resolve; }));
    await act(async () => {
      const read = hook.result.current.list.refetch({ cancelRefetch: false });
      await hook.result.current.remove.mutateAsync(old.id);
      finish({ updated: [old], deletedIds: [], generation: "first", serverTime: T1 });
      await read;
    });
    expect(api.listChanges).toHaveBeenCalledTimes(2);
    expect(api.listChanges.mock.calls[0][1].aborted).toBe(true);
    expect(qc.getQueryData(expensesQueryKey)).toEqual({ items: [], generation: "new", serverTime: T3 });
  });

  it("keeps a confirmed deletion when the old read settles in the same turn and the next fails", async () => {
    const old = row(1, 1, T0);
    api.listExpenses.mockResolvedValueOnce({ items: [old], generation: "base", serverTime: T0 });
    const { hook, qc } = setup();
    await waitFor(() => expect(hook.result.current.list.isSuccess).toBe(true));
    let finishRead!: (value: ExpenseChanges) => void;
    let finishWrite!: () => void;
    api.listChanges
      .mockReturnValueOnce(new Promise((resolve) => { finishRead = resolve; }))
      .mockRejectedValueOnce(new Error("network lost"));
    api.deleteExpense.mockImplementationOnce(() => new Promise((resolve) => {
      finishWrite = () => resolve({ updated: [], deletedIds: [old.id], generation: "deleted" });
    }));
    await act(async () => {
      const read = hook.result.current.list.refetch({ cancelRefetch: false });
      const write = hook.result.current.remove.mutateAsync(old.id);
      await waitFor(() => expect(api.deleteExpense).toHaveBeenCalledOnce());
      finishWrite();
      finishRead({ updated: [old], deletedIds: [], generation: "first", serverTime: T1 });
      await Promise.all([read, write]);
    });
    expect(api.listChanges).toHaveBeenCalledTimes(2);
    expect(qc.getQueryData(expensesQueryKey)).toMatchObject({ items: [], generation: "deleted" });
  });

  it("keeps the cursor after the default 5-minute gc window", async () => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"], shouldAdvanceTime: true });
    const { hook } = setup();
    await waitFor(() => expect(hook.result.current.list.isSuccess).toBe(true));

    act(() => {
      vi.advanceTimersByTime(6 * 60 * 1000);
    });

    await act(() => hook.result.current.list.refetch({ cancelRefetch: false }));
    expect(api.listChanges).toHaveBeenCalledWith(expect.objectContaining({ serverTime: T0 }), expect.any(AbortSignal));
    expect(api.listExpenses).toHaveBeenCalledTimes(1);
  });
});

describe("mergeChanges", () => {
  it("drops a row that is in both the updated and the deleted bucket", () => {
    const r = row(1, 2, T1);
    expect(mergeChanges([r], [r], [1])).toEqual([]);
    expect(mergeChanges([], [r], [1])).toEqual([]);
  });
});
