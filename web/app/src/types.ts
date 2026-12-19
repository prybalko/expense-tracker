export type User = {
  id: number;
  username: string;
};

export type CategoryColor = {
  bg: string;
  ink: string;
};

export type Category = {
  slug: string;
  label: string;
  icon: string;
  color: CategoryColor;
};

export type Expense = {
  id: number;
  amount: number;
  description: string;
  category: string;
  date: string;
  user_id?: number | null;
  updated_at: string;
};

export type ExpensePage = {
  items: Expense[];
  serverTime: string;
  generation: string;
  baseGeneration?: string;
};

export type ExpenseChanges = {
  updated: Expense[];
  deletedIds: number[];
  serverTime: string;
  generation: string;
};

export type CategoryBreakdown = {
  category: string;
  total: number;
  count: number;
  percentage: number;
};

type SpendingSummary = {
  year: number;
  total: number;
  percentageChange: number;
  isIncrease: boolean;
  hasChange: boolean;
  averageSpending: number;
  categories: CategoryBreakdown[];
  prevYear: number;
};

export type Insights = SpendingSummary & {
  monthName: string;
  isCurrentPeriod: boolean;
  prevMonth: number;
};

export type YearInsights = SpendingSummary & {
  series: number[];
  elapsedMonths: number;
  isCurrentYear: boolean;
};

export type CreateExpenseInput = {
  amount: number;
  description: string;
  category: string;
  date?: string;
};

export type UpdateExpenseInput = {
  amount?: number;
  description?: string;
  category?: string;
  date?: string;
};
