export type Field = {
  key: string;
  label: string;
  kind: "select" | "number" | "date" | "text";
  required: boolean;
  options?: Record<string, string>;
};

export type Service = {
  id: string;
  name: string;
  description: string;
  example: string;
  policy: "area" | "diagnosis";
  version: number;
  fields: Field[];
  rates: Record<string, number>;
  windowRate?: number;
};

export type Value = {
  value: string;
  source: "model" | "rules" | "customer" | "manager";
  evidence?: string;
  previous?: string;
};

export type Quote = { area: string; rate: number; total: number };
export type Summary = { missing: string[]; ready: boolean; quote: Quote | null };
export type Mode = "polza" | "rules" | "manual" | "fallback";

export type Analysis = {
  id: string;
  service: Service;
  text: string;
  fields: Record<string, Value>;
  mode: Mode;
  date: string;
  summary: Summary;
  intent?: OrderIntent;
};

export type Status = "new" | "waiting" | "accepted" | "closed";
export type LeadAction = "edit" | "accept" | "clarify" | "close" | "reopen";
export type OrderAction = "publish_estimate" | "auto_estimate" | "estimate_confirmed" | "record_assignment" | "sync_assignment" | "book_repeat";
export type Lead = Analysis & {
  number: number;
  customer: string;
  contact: string;
  status: Status;
  version: number;
  created: string;
  readyAtIntake: boolean;
  clarifications: number;
  events: { at: string; action: LeadAction | OrderAction | "submitted" }[];
  order?: Order;
  orderCheck?: Audit;
  orderPlan?: BudgetPlan;
  managerReason?: string;
  oven?: { kind?: string; count?: number; evidence: string };
  extras?: { code: string; label: string; variant?: string; count?: number; evidence: string }[];
  autoConfirmed?: boolean;
  visitState?: { status: "awaiting" | "booked" | "attention"; reason?: string; booking?: VisitBooking; timeZone: string };
};

export type Services = { services: Service[]; today: string };
export type Receipt = { number: number; ready: boolean };

export class ApiError extends Error {
  constructor(public status: number, message: string) {
    super(message);
  }
}

export function message(error: unknown) {
  return error instanceof ApiError ? error.message : "Связь с сервером прервалась. Повторите попытку.";
}

export async function api<T>(path: string, method = "GET", data?: unknown): Promise<T> {
  const response = await fetch("/api" + path, {
    method,
    headers: method === "GET" ? {} : { "X-Intake-Request": "1", "Content-Type": "application/json" },
    body: data === undefined ? undefined : JSON.stringify(data),
  });
  const result = await response.json().catch(() => null);
  if (!response.ok || result === null) {
    throw new ApiError(response.status, result?.error ?? "Сервис недоступен. Повторите попытку.");
  }
  return result as T;
}

export const money = (kopecks: number) => rubles.format(kopecks / 100);
const rubles = new Intl.NumberFormat("ru-RU", {
  style: "currency", currency: "RUB", minimumFractionDigits: 0, maximumFractionDigits: 2,
});
const dayFormat = new Intl.DateTimeFormat("ru-RU", { day: "numeric", month: "long", year: "numeric" });
const timeFormat = new Intl.DateTimeFormat("ru-RU", { dateStyle: "medium", timeStyle: "short" });

export function display(field: Field, value: string) {
  if (field.kind === "select") return field.options?.[value] ?? value;
  if (field.kind === "date" && /^\d{4}-\d{2}-\d{2}$/.test(value)) {
    return dayFormat.format(new Date(value + "T12:00:00"));
  }
  if (field.kind === "number") return value.replace(".", ",") + " м²";
  return value;
}

export const timestamp = (value: string) => timeFormat.format(new Date(value));
export const leadNumber = (value: number) => "№ " + String(value).padStart(3, "0");

export type OrderIntent = { budget: number; windows: number; requiredWindows: number };
export type Option = "full" | "fit";

export type ExtraLine = { code?: string; label?: string; unit?: string; count: number; rate: number; minutes: number; version: number };
export type OvenLine = ExtraLine;
export type Estimate = {
  kind: string; service: string; area: string; base: number; windows: number; rate: number; total: number;
  oven?: OvenLine; extras?: ExtraLine[]; tariffVersion?: number;
};

export type BudgetPlan = { full: Estimate | null; fit: Estimate | null; overBy: number };
export type Offer = { token: string; revision: number; estimate: Estimate; requested: number; budget: number; created: string; automatic?: boolean };
export type Confirmation = { revision: number; estimate: Estimate; at: string };
export type Assignment = {
  kind: string; area: string; windows: number; total: number; invoice: number | null;
  ovens?: number; extraCounts?: Record<string, number>; revision?: number; at?: string;
};
export type DeferredWork = { windows: number; reminder?: string; booked?: string; oven?: OvenLine; extras?: ExtraLine[] };
export type RepeatBooking = { windows: number; rate: number; day: string; at: string; orderId?: string;
  visit?: VisitBooking; total?: number; extras?: ExtraLine[]; cancelled?: boolean };

export type Order = {
  intent: OrderIntent; selection?: Option; offer?: Offer; confirmations: Confirmation[];
  assignment?: Assignment; deferred?: DeferredWork; bookings?: RepeatBooking[]; oven?: OvenLine; extras?: ExtraLine[];
};

export type Audit = {
  status: "match" | "mismatch" | "review"; revision?: number; notes: string[];
  assignmentMismatch: boolean; windowDelta: number; ovenDelta?: number; totalDelta: number; invoiceDelta: number | null;
};

export type AuditRow = { id: string; number: number; customer: string; audit: Audit };

export type EstimateView = {
  number: number; revision: number; estimate: Estimate; remaining: number; budget: number;
  today: string; expires: string; state: "pending" | "confirmed" | "expired"; reminder?: string; deferredOvens?: number; deferredExtras?: ExtraLine[];
  repeatDate?: string;
};

export type RepeatPreview = { windows: number; rate: number; total: number; today: string; extras?: ExtraLine[]; crm: boolean };
export type Reminder = { id: string; number: number; customer: string; date: string };

export type VisitSlot = { id: string; start: string; end: string; crew: string };
export type VisitBooking = { id: string; slot: VisitSlot; revision?: number };
export type VisitView = {
  enabled: boolean;
  today?: string;
  lastDay?: string;
  timeZone?: string;
  range?: { from: string; to: string };
  slots?: VisitSlot[];
  booking?: VisitBooking;
  durationMinutes?: number;
  unsupported?: boolean;
  recheck?: boolean;
  moveBlocked?: boolean;
  reason?: string;
};
export type CrewLoad = {
  day: string; crew: string; visits: number; workMinutes: number; travelMinutes: number; capacityMinutes: number;
};
export type Schedule = VisitView & {
  entries: { slot: VisitSlot; state: string; number?: number; orderId?: string; repeat?: boolean }[];
  loads?: CrewLoad[];
};
