import { useMemo, useState } from "react";
import {
  useMutation,
  useQuery,
  useQueryClient,
  queryOptions,
  type UseQueryResult,
} from "@tanstack/react-query";
import {
  createExpense,
  deleteExpense,
  listChanges,
  listExpenses,
  updateExpense,
  type ExpenseWrite,
} from "../api/expenses";
import { ApiError } from "../api/client";
import { getMe } from "../api/auth";
import type {
  ExpensePage,
  Expense,
  User,
} from "../types";

export const expensesQueryKey = ["expenses"] as const;

export const currentUserQueryKey = ["auth", "me"] as const;

// Infinity is safe: identity only changes on re-login, which clears the cache.
export function useCurrentUser(): UseQueryResult<User, Error> {
  return useQuery<User, Error>({
    queryKey: currentUserQueryKey,
    queryFn: () => getMe(),
    staleTime: Infinity,
    gcTime: Infinity,
  });
}

// Rows with no user_id count as the user's own.
export function isOwnExpense(e: Expense, me: User | null | undefined): boolean {
  return e.user_id == null || (me != null && e.user_id === me.id);
}

export function mergeChanges(
  prev: Expense[] | undefined,
  updated: Expense[],
  deletedIds: number[],
): Expense[] {
  const base = prev ?? [];
  if (!updated.length && !deletedIds.length) return base;
  const rows = new Map(base.map((row) => [row.id, row]));
  for (const row of updated) rows.set(row.id, row);
  for (const id of deletedIds) rows.delete(id);
  return [...rows.values()].sort((a, b) =>
    a.date === b.date ? b.id - a.id : a.date < b.date ? 1 : -1,
  );
}

export const ledgerQuery = queryOptions({
  queryKey: expensesQueryKey,
  queryFn: async ({ client, signal }): Promise<ExpensePage> => {
    const page = client.getQueryData<ExpensePage>(expensesQueryKey);
    if (!page?.generation) return listExpenses(signal);
    try {
      const changes = await listChanges(page, signal);
      return {
        items: mergeChanges(page.items, changes.updated, changes.deletedIds),
        serverTime: changes.serverTime,
        generation: changes.generation,
      };
    } catch (error) {
      if (error instanceof ApiError && error.status === 412) return listExpenses(signal);
      throw error;
    }
  },
  retry: false,
  networkMode: "always",
  refetchOnReconnect: false,
  staleTime: Infinity,
  gcTime: Infinity,
});

function items(page: ExpensePage) {
  return page.items;
}

export function useAllExpenses() {
  return useQuery({ ...ledgerQuery, select: items });
}

export function useCategoryView(
  year: number,
  month: number | null,
  label: string,
  mineOnly = false,
): {
  items: Expense[];
  total: number;
  count: number;
  monthTotal: number;
  pct: number;
  isLoading: boolean;
} {
  const query = useAllExpenses();
  const meQuery = useCurrentUser();
  const me = meQuery.data;
  const view = useMemo(() => {
    const all = mineOnly
      ? (query.data ?? []).filter((e) => isOwnExpense(e, me))
      : (query.data ?? []);
    const inScope = (iso: string): boolean => {
      if (!iso || iso.length < 10) return false;
      if (parseInt(iso.slice(0, 4), 10) !== year) return false;
      if (month != null && parseInt(iso.slice(5, 7), 10) !== month) {
        return false;
      }
      return true;
    };
    const items = all.filter((e) => e.category === label && inScope(e.date));
    let total = 0;
    for (const e of items) total += e.amount;
    let monthTotal = 0;
    for (const e of all) {
      if (inScope(e.date)) monthTotal += e.amount;
    }
    const pct = monthTotal > 0 ? (total / monthTotal) * 100 : 0;
    return { items, total, count: items.length, monthTotal, pct };
  }, [query.data, year, month, label, mineOnly, me]);
  // Mine-scoped numbers are wrong until the current user is known.
  return {
    ...view,
    isLoading: query.isLoading || (mineOnly && meQuery.isLoading),
  };
}

function useExpenseWrite<T>(
  write: (input: T, generation?: string) => Promise<ExpenseWrite>,
) {
  const qc = useQueryClient();
  const filter = { queryKey: expensesQueryKey };
  // An open edit form can outlive a restore that reuses its row ID.
  const [openedAt] = useState(() => qc.getQueryData<ExpensePage>(expensesQueryKey)?.generation);
  return useMutation({
    mutationFn: (input: T) =>
      write(input, openedAt ?? qc.getQueryData<ExpensePage>(expensesQueryKey)?.generation),
    onSuccess: async ({ updated, deletedIds, generation }) => {
      // A settled request can still be waiting to publish its result.
      const reading = qc.isFetching(filter) > 0;
      if (reading) await qc.cancelQueries(filter);
      const page = qc.setQueryData<ExpensePage>(expensesQueryKey, (prev) =>
        prev && {
          ...prev,
          // Keep the last complete sync as the starting point for peer changes.
          baseGeneration: prev.baseGeneration ?? prev.generation,
          generation,
          items: mergeChanges(prev.items, updated, deletedIds),
        },
      );
      if (reading || !page?.generation) void qc.refetchQueries(filter);
    },
    onError: (error) => {
      if (error instanceof ApiError && error.status === 412) void qc.refetchQueries(filter);
    },
  });
}

export function useCreateExpense() {
  return useExpenseWrite(createExpense);
}

export function useUpdateExpense() {
  return useExpenseWrite(updateExpense);
}

export function useDeleteExpense() {
  return useExpenseWrite(deleteExpense);
}
