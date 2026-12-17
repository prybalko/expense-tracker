import { request } from "./client";
import type {
  CreateExpenseInput,
  Expense,
  ExpenseChanges,
  ExpensePage,
  UpdateExpenseInput,
} from "../types";

const generationHeader = "X-Ledger-Generation";

export function listExpenses(signal: AbortSignal): Promise<ExpensePage> {
  return request("/api/expenses", { signal });
}

export function listChanges(
  { serverTime, generation, baseGeneration }: ExpensePage,
  signal: AbortSignal,
): Promise<ExpenseChanges> {
  return request("/api/expenses/changes", {
    query: { since: serverTime, after: baseGeneration },
    headers: { [generationHeader]: generation },
    timeoutMs: 10_000,
    signal,
  });
}

export function getExpense(id: number): Promise<Expense> {
  return request<Expense>(`/api/expenses/${id}`);
}

export type ExpenseWrite = Pick<ExpenseChanges, "updated" | "deletedIds" | "generation">;

async function writeExpense(
  method: "POST" | "PATCH" | "DELETE",
  generation: string | undefined,
  id?: number,
  body?: CreateExpenseInput | UpdateExpenseInput,
): Promise<ExpenseWrite> {
  let nextGeneration = "";
  const path = id === undefined ? "/api/expenses" : `/api/expenses/${id}`;
  const row = await request<Expense | void>(path, {
    method,
    body,
    headers: generation ? { [generationHeader]: generation } : {},
    onSuccessHeaders: (headers) => {
      nextGeneration = headers.get(generationHeader) ?? "";
    },
  });
  return {
    updated: row ? [row] : [],
    deletedIds: method === "DELETE" && id !== undefined ? [id] : [],
    generation: nextGeneration,
  };
}

export function createExpense(input: CreateExpenseInput, generation?: string) {
  return writeExpense("POST", generation, undefined, input);
}

export function updateExpense(
  { id, patch }: { id: number; patch: UpdateExpenseInput },
  generation?: string,
) {
  return writeExpense("PATCH", generation, id, patch);
}

export function deleteExpense(id: number, generation?: string) {
  return writeExpense("DELETE", generation, id);
}
