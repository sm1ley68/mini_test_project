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
};

export type Status = "new" | "waiting" | "accepted" | "closed";
export type LeadAction = "edit" | "accept" | "clarify" | "close" | "reopen";
export type Lead = Analysis & {
  number: number;
  customer: string;
  contact: string;
  status: Status;
  version: number;
  created: string;
  readyAtIntake: boolean;
  clarifications: number;
  events: { at: string; action: LeadAction | "submitted" }[];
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
