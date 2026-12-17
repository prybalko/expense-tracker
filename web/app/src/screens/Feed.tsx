import { useEffect, useMemo, useRef, useState } from "react";
import { useNavigate } from "react-router-dom";
import { theme, FONT } from "../theme";
import { Hero } from "../components/Hero";
import { DayGroup } from "../components/DayGroup";
import { TabBar } from "../components/TabBar";
import { PullToRefreshIndicator } from "../components/PullToRefreshIndicator";
import { useAllExpenses } from "../hooks/useExpenses";
import { deriveInsights } from "../insights/derive";
import { useCategoryLookup } from "../hooks/useCategoryLookup";
import { dayLabel, groupByDay } from "../groupByDay";
import { MONTH_NAMES } from "../dates";
import { StatusNote } from "../components/StatusNote";
import { usePullToRefresh } from "../hooks/usePullToRefresh";
import { useToday } from "../hooks/useToday";
import type { Expense } from "../types";

const PAGE = 50;

export function Feed() {
  const t = theme;
  const navigate = useNavigate();
  const today = useToday();
  const expenses = useAllExpenses();
  const lookup = useCategoryLookup();
  const slugFor = lookup.slugByLabel;

  const scrollRef = useRef<HTMLDivElement | null>(null);
  const pull = usePullToRefresh(scrollRef, async () => {
    await expenses.refetch({ cancelRefetch: false });
  });

  const [visible, setVisible] = useState(PAGE);
  const allItems = useMemo<Expense[]>(
    () => expenses.data ?? [],
    [expenses.data],
  );
  const visibleItems = useMemo(
    () => allItems.slice(0, visible),
    [allItems, visible],
  );
  const grouped = useMemo(() => groupByDay(visibleItems), [visibleItems]);
  const hasMore = visible < allItems.length;

  const sentinelRef = useRef<HTMLDivElement | null>(null);
  useEffect(() => {
    const el = sentinelRef.current;
    if (!el || !hasMore) return;
    const obs = new IntersectionObserver(
      (entries) => {
        for (const entry of entries) {
          if (entry.isIntersecting) {
            setVisible((v) => v + PAGE);
          }
        }
      },
      { rootMargin: "200px" },
    );
    obs.observe(el);
    return () => obs.disconnect();
  }, [hasMore]);

  const insights = useMemo(
    () => deriveInsights(allItems, today.getFullYear(), today.getMonth() + 1, today),
    [allItems, today],
  );

  return (
    <div
      data-testid="feed-screen"
      style={{
        position: "relative",
        height: "100dvh",
        overflow: "hidden",
        background: t.bg,
        color: t.ink,
        fontFamily: FONT,
        display: "flex",
        flexDirection: "column",
      }}
    >
      <PullToRefreshIndicator
        pullDistance={pull.pullDistance}
        committed={pull.committed}
        isRefreshing={pull.isRefreshing}
      />
      <div
        ref={scrollRef}
        className="scroll-y"
        style={{
          flex: 1,
          padding: "calc(12px + env(safe-area-inset-top)) 16px 12px",
          transform: `translateY(${pull.pullDistance}px)`,
          transition: pull.pullDistance === 0 ? "transform 220ms ease-out" : "none",
        }}
      >
        <Hero
          monthName={insights.monthName}
          total={insights.total}
          hasChange={insights.hasChange}
          isIncrease={insights.isIncrease}
          percentageChange={insights.percentageChange}
          prevMonthName={MONTH_NAMES[insights.prevMonth - 1]}
        />
        <div style={{ marginTop: 18 }}>
          {expenses.isLoading ? (
            <StatusNote>Loading...</StatusNote>
          ) : expenses.isError && !expenses.data ? (
            <StatusNote>Couldn’t load expenses. Pull down to retry.</StatusNote>
          ) : grouped.length === 0 ? (
            <StatusNote>No expenses yet. Tap + to add your first one.</StatusNote>
          ) : (
            grouped.map(({ day, items }) => (
              <DayGroup
                key={day}
                label={dayLabel(day, today)}
                items={items}
                slugFor={slugFor}
                onItemClick={(e) => navigate(`/edit/${e.id}`)}
              />
            ))
          )}
          <div ref={sentinelRef} style={{ height: 1 }} />
        </div>
      </div>
      <TabBar
        current="feed"
        onNavigate={(id) => navigate(id === "feed" ? "/" : "/insights")}
        onAdd={() => navigate("/add")}
      />
    </div>
  );
}
