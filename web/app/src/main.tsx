import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import "./index.css";
import App from "./App";
import { readSnapshot } from "./api/snapshot";
import { expensesQueryKey } from "./hooks/useExpenses";

const queryClient = new QueryClient({
  defaultOptions: {
    queries: { retry: 1, refetchOnWindowFocus: false },
    mutations: { networkMode: "always", retry: false },
  },
});

async function start() {
  const snapshot = await readSnapshot();
  if (snapshot) queryClient.setQueryData(expensesQueryKey, snapshot);
  createRoot(document.getElementById("root")!).render(
    <StrictMode>
      <QueryClientProvider client={queryClient}>
        <App />
      </QueryClientProvider>
    </StrictMode>,
  );
}

void start();
