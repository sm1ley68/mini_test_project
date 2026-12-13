import type { ReactNode } from "react";
import { money, type Field, type Quote, type Service, type Value } from "./api";

export function Button({
  children, kind = "secondary", disabled, type = "button", onClick,
}: {
  children: ReactNode;
  kind?: "primary" | "secondary" | "text";
  disabled?: boolean;
  type?: "button" | "submit";
  onClick?: () => void;
}) {
  return <button className={`button ${kind}`} type={type} onClick={onClick} disabled={disabled}>{children}</button>;
}

export function Alert({ text }: { text: string }) {
  return text ? <p className="alert" role="alert">{text}</p> : null;
}

export function CustomerAction({ label, detail, caption, disabled }: {
  label: string; detail: string; caption: string; disabled: boolean;
}) {
  return <div className="customer-action">
    <div className="customer-action-detail"><small>{caption}</small><strong>{detail}</strong></div>
    <Button type="submit" kind="primary" disabled={disabled}>{label}</Button>
  </div>;
}

export function Price({ service, quote, baseOnly }: { service: Service; quote: Quote | null; baseOnly?: boolean }) {
  if (service.policy === "diagnosis") {
    return <div className="quote"><strong>Цена после диагностики</strong><p>Мастер согласует стоимость после осмотра.</p></div>;
  }
  if (!quote) {
    return <div className="quote"><strong>Предварительная стоимость</strong><p>Для расчёта нужны вид уборки, площадь и ставка в прайсе.</p></div>;
  }
  return <div className="quote">
    <p>{baseOnly ? "Стоимость базовой уборки" : "Предварительная стоимость"}</p>
    <strong className="amount">{money(quote.total)}</strong>
    <p>{quote.area.replace(".", ",")} м² × {money(quote.rate)} за м²</p>
  </div>;
}

export function FieldInput({
  field, value, onChange, date, detail,
}: {
  field: Field; value: string; onChange: (value: string) => void; date: string; detail?: string;
}) {
  return <label className="label">
    <span>{field.label}{field.required && <small className="required">Обязательно</small>}</span>
    {field.kind === "select"
      ? <select value={value} onChange={(event) => onChange(event.target.value)}>
          <option value="">Выберите</option>
          {Object.entries(field.options ?? {}).map(([key, text]) => <option key={key} value={key}>{text}</option>)}
        </select>
      : <input
          type={field.kind} value={value} onChange={(event) => onChange(event.target.value)}
          min={field.kind === "date" ? date : field.kind === "number" ? 1 : undefined}
          max={field.kind === "number" ? 1000 : undefined}
          step={field.kind === "number" ? "0.01" : undefined}
          maxLength={field.kind === "text" ? 200 : undefined}
        />}
    {detail && <small>{detail}</small>}
  </label>;
}

export function origin(field?: Value) {
  if (!field) return "";
  const previous = field.previous ? ` · раньше «${field.previous}»` : "";
  if (field.source === "model" || field.source === "rules") return `Из запроса «${field.evidence}»${previous}`;
  if (field.source === "manager") return "Уточнил менеджер" + previous;
  return "Уточнил клиент" + previous;
}
