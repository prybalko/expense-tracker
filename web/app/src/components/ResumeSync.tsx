import { useEffect } from "react";
import { useQuery } from "@tanstack/react-query";
import { Outlet } from "react-router-dom";
import { ledgerQuery } from "../hooks/useExpenses";
import { useSyncOnVisible } from "../hooks/usePullToRefresh";
import { useErrorBanner } from "../hooks/useErrorBanner";
import { messageForReadError } from "../api/errors";
import { saveSnapshot } from "../api/snapshot";

export function ResumeSync() {
  const { data, error, refetch, isFetchedAfterMount } = useQuery({
    ...ledgerQuery,
    refetchOnMount: "always",
  });
  const { showError } = useErrorBanner();

  useSyncOnVisible(() => {
    void refetch({ cancelRefetch: false });
  });

  useEffect(() => {
    if (data && isFetchedAfterMount) saveSnapshot(data);
  }, [data, isFetchedAfterMount]);

  useEffect(() => {
    if (error) showError(messageForReadError(error));
  }, [error, showError]);

  return <Outlet />;
}
