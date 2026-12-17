// @vitest-environment jsdom
import { describe, it, expect, afterEach, vi } from "vitest";
import { render, cleanup, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router-dom";
import { ResumeSync } from "./ResumeSync";
import { ErrorBannerProvider } from "../hooks/useErrorBanner";
import { expensesQueryKey } from "../hooks/useExpenses";
import { listChanges, listExpenses } from "../api/expenses";
import { saveSnapshot } from "../api/snapshot";

vi.mock("../api/expenses");
vi.mock("../api/snapshot");

const initial = { generation: "base", items: [], serverTime: "2026-12-01T10:00:00Z" };
const delta = { generation: "new", updated: [], deletedIds: [], serverTime: "2026-12-01T10:01:00Z" };

function mount(cached: boolean) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  if (cached) client.setQueryData(expensesQueryKey, initial);
  vi.mocked(listExpenses).mockResolvedValue(initial);
  vi.mocked(listChanges).mockResolvedValue(delta);
  render(
    <QueryClientProvider client={client}>
      <ErrorBannerProvider>
        <MemoryRouter><ResumeSync /></MemoryRouter>
      </ErrorBannerProvider>
    </QueryClientProvider>,
  );
}

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
});

describe("ResumeSync", () => {
  it("only requests changes on a cached launch and saves the advanced cursor", async () => {
    mount(true);
    await waitFor(() => expect(saveSnapshot).toHaveBeenCalledWith({
      items: [], serverTime: delta.serverTime, generation: delta.generation,
    }));
    expect(listChanges).toHaveBeenCalledWith(initial, expect.any(AbortSignal));
    expect(listExpenses).not.toHaveBeenCalled();
  });

  it("fetches a missing snapshot once and syncs on resume", async () => {
    mount(false);
    await waitFor(() => expect(saveSnapshot).toHaveBeenCalledWith(initial));
    expect(listChanges).not.toHaveBeenCalled();
    window.dispatchEvent(new Event("focus"));
    await waitFor(() => expect(listChanges).toHaveBeenCalledTimes(1));
    expect(listExpenses).toHaveBeenCalledTimes(1);
  });
});
