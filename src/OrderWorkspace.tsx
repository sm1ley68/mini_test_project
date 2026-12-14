import { useEffect, useImperativeHandle, useRef, useState, type FormEvent, type Ref } from "react";
import {
  api, ApiError, leadNumber, message, money, timestamp,
  type Assignment, type Audit, type AuditRow, type BudgetPlan, type Lead, type Option, type OrderIntent, type RepeatPreview,
} from "./api";
import { BudgetFields, emptyIntent, EstimateLines, maxOrderRubles } from "./Budget";
import { Alert, Button } from "./components";
import { focusWithoutJump, SmoothRegion } from "./motion";
import { VisitPicker } from "./VisitBooking";

const auditLabels = { match: "Совпадает", mismatch: "Есть расхождение", review: "Ручная проверка" };
const auditClass = { match: "good", mismatch: "wait", review: "" };
const readableDate = (value: string) => value.split("-").reverse().join(".");
const signedMoney = (value: number) => value > 0 ? "+" + money(value) : money(value);

export function AuditStatus({ audit }: { audit: Audit }) {
  return <span className={`status ${auditClass[audit.status]}`}>{auditLabels[audit.status]}</span>;
}

export function AuditReport({ rows, onChoose }: { rows: AuditRow[]; onChoose: (id: string) => void }) {
  return <section className="panel pad order-audit motion-result" aria-label="Сверка открытых заказов">
    <h2>Сверка открытых заказов</h2>
    <div className="audit-counts">
      <span>Совпали <strong>{rows.filter((row) => row.audit.status === "match").length}</strong></span>
      <span>Расхождения <strong>{rows.filter((row) => row.audit.status === "mismatch").length}</strong></span>
      <span>Ручная проверка <strong>{rows.filter((row) => row.audit.status === "review").length}</strong></span>
    </div>
    {rows.length ? <ul className="audit-list">
      {rows.map((row) => <li key={row.id}>
        <button type="button" className="button text" onClick={() => onChoose(row.id)}>{leadNumber(row.number)} · {row.customer}</button>
        <AuditStatus audit={row.audit} />
        {row.audit.notes.length > 0 && <small>{row.audit.notes.join(" ")}</small>}
      </li>)}
    </ul> : <p className="muted">Открытых заказов со сметой или бюджетом пока нет.</p>}
  </section>;
}

type StaffAction = "publish_estimate" | "record_assignment" | "sync_assignment" | "book_repeat";
type OrderInput = {
  intent?: OrderIntent; choice?: Option; assignment?: Assignment; repeatDate?: string; repeatRate?: number;
};

export type OrderWorkspaceActions = {
  prepareEstimate: () => void;
  editInvoice: () => void;
  syncAssignment: () => Promise<void>;
};

export function OrderWorkspace({ lead, onUpdate, onLogout, onReload, ref, onDeskFeedback }: {
  lead: Lead; onUpdate: (lead: Lead) => void; onLogout: () => void; onReload: () => void;
  ref: Ref<OrderWorkspaceActions>; onDeskFeedback: (error: string, notice: string) => void;
}) {
  const order = lead.order;
  const approved = order?.confirmations.at(-1);
  const extraScope = order?.extras?.filter((line) => line.code && line.code !== "oven_inside") ?? [];
  const offer = order?.offer;
  const assignment = order?.assignment;
  const check = lead.orderCheck;
  const deferred = order?.deferred;
  const activeRepeat = order?.bookings?.findLast((item) => !item.cancelled && item.visit && Date.parse(item.visit.slot.start) > Date.now());
  const canEdit = lead.status !== "closed";
  const [composer, setComposer] = useState<number>();
  const [editAssignment, setEditAssignment] = useState<number>();
  const [intent, setIntent] = useState<OrderIntent>(emptyIntent);
  const [draftAssignment, setDraftAssignment] = useState<Assignment>();
  const [plan, setPlan] = useState<BudgetPlan>();
  const [repeat, setRepeat] = useState<RepeatPreview>();
  const [repeatDate, setRepeatDate] = useState("");
  const [copyValue, setCopyValue] = useState("");
  const [notice, setNotice] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const composerHeading = useRef<HTMLHeadingElement>(null);
  const invoiceInput = useRef<HTMLInputElement>(null);
  const focusInvoice = useRef(false);

  useEffect(() => {
    if (composer !== undefined) focusWithoutJump(composerHeading.current, "center");
  }, [composer]);

  useEffect(() => {
    if (editAssignment !== undefined && focusInvoice.current) {
      focusWithoutJump(invoiceInput.current, "center");
      focusInvoice.current = false;
    }
  }, [editAssignment]);

  function handleError(reason: unknown) {
    setError(message(reason));
    if (reason instanceof ApiError && reason.status === 401) onLogout();
    if (reason instanceof ApiError && reason.status === 409) onReload();
  }

  async function change(action: StaffAction, values: OrderInput, version = lead.version, fromDesk = false) {
    if (busy) return;
    setBusy(true);
    setError("");
    setNotice("");
    try {
      const updated = await api<Lead>(`/manager/leads/${lead.id}/order`, "POST", { action, version, ...values });
      onUpdate(updated);
      if (action === "publish_estimate") { setComposer(undefined); setPlan(undefined); }
      if (action === "record_assignment") setEditAssignment(undefined);
      if (action === "book_repeat") setRepeat(undefined);
      const feedback = {
        publish_estimate: "Смета готова. Передайте ссылку клиенту.",
        record_assignment: "Переданные данные сохранены.",
        sync_assignment: "Задание обновлено по подтверждённой смете.",
        book_repeat: "Повторная запись отмечена.",
      }[action];
      if (fromDesk) {
        const invoiceNote = updated.orderCheck?.invoiceDelta
          ? " Сумма счёта всё ещё отличается." : "";
        onDeskFeedback("", feedback + invoiceNote);
      } else setNotice(feedback);
    } catch (reason) {
      handleError(reason);
      if (fromDesk) onDeskFeedback(message(reason), "");
    } finally { setBusy(false); }
  }

  async function preview() {
    setBusy(true);
    setError("");
    try {
      setPlan(await api<BudgetPlan>(`/manager/leads/${lead.id}/budget`, "POST", intent));
    } catch (reason) {
      setPlan(undefined);
      handleError(reason);
    } finally { setBusy(false); }
  }

  async function prepareRepeat() {
    setBusy(true);
    setError("");
    try {
      const next = await api<RepeatPreview>(`/manager/leads/${lead.id}/repeat`);
      setRepeat(next);
      setRepeatDate(next.today);
    } catch (reason) {
      handleError(reason);
    } finally { setBusy(false); }
  }

  async function copy(value: string) {
    setCopyValue("");
    try {
      await navigator.clipboard.writeText(value);
      setNotice("Скопировано.");
    } catch {
      setCopyValue(value);
    }
  }

  function startEstimate() {
    setIntent(order?.intent ?? emptyIntent);
    setPlan(undefined);
    setComposer(lead.version);
  }

  function startAssignment() {
    setDraftAssignment(assignment ?? {
      kind: approved?.estimate.kind ?? lead.fields.kind?.value ?? "",
      area: approved?.estimate.area ?? lead.fields.area?.value ?? "",
      windows: approved?.estimate.windows ?? offer?.estimate.windows ?? 0,
      ovens: approved?.estimate.oven?.count ?? offer?.estimate.oven?.count ?? 0,
      extraCounts: Object.fromEntries((approved?.estimate.extras ?? offer?.estimate.extras ?? [])
        .filter((line) => line.code && line.code !== "oven_inside").map((line) => [line.code, line.count])),
      total: approved?.estimate.total ?? offer?.estimate.total ?? lead.summary.quote?.total ?? 0,
      invoice: null,
    });
    setEditAssignment(lead.version);
  }

  useImperativeHandle(ref, () => ({
    prepareEstimate() {
      if (busy) return;
      if (composer === undefined) startEstimate();
      else focusWithoutJump(composerHeading.current, "center");
    },
    editInvoice() {
      if (busy) return;
      if (editAssignment === undefined) {
        focusInvoice.current = true;
        startAssignment();
      } else focusWithoutJump(invoiceInput.current, "center");
    },
    syncAssignment: () => change("sync_assignment", {}, lead.version, true),
  }));

  function saveAssignment(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (draftAssignment) void change("record_assignment", { assignment: draftAssignment }, editAssignment);
  }

  const link = offer ? new URL("/estimate/" + offer.token, location.origin).href : "";
  const kinds = lead.service.fields.find((field) => field.key === "kind")?.options ?? {};

  return <section className="order-box order-workspace" id="order-workspace" aria-label="Смета и сверка">
    <h3>Смета и сверка перед выездом</h3>
    <SmoothRegion>
      <Alert text={error} />
      {notice && <p className="notice positive" role="status">{notice}</p>}
      {copyValue && <label className="label"><span>Текст для копирования</span><textarea readOnly value={copyValue} onFocus={(event) => event.target.select()} /></label>}
      {order && <p className="muted order-copy">
        {order.intent.budget ? `Бюджет ${money(order.intent.budget)}. ` : ""}
        Окон в запросе {order.intent.windows}, обязательно сейчас {order.intent.requiredWindows}.
        {!offer && order.selection && (order.selection === "fit" ? " Клиент выбрал вариант в бюджете." : " Клиент выбрал полный заказ.")}
      </p>}
      {!offer && !!lead.orderPlan?.overBy && !lead.orderPlan.fit && <p className="notice">
        Обязательные работы дороже бюджета. Полный состав превышает лимит на {money(lead.orderPlan.overBy)}.
      </p>}
      {canEdit && composer === undefined && <Button disabled={busy} onClick={startEstimate}>{offer ? "Подготовить новую версию" : "Подготовить смету"}</Button>}
      {composer !== undefined && <form className="order-sub manager-reveal" onSubmit={(event) => { event.preventDefault(); void preview(); }}>
        <h4 tabIndex={-1} ref={composerHeading}>Состав предложения</h4>
        <fieldset disabled={busy}>
          <BudgetFields intent={intent} onChange={(value) => { setIntent(value); setPlan(undefined); }} />
          <div className="controls">
            <Button type="submit">Рассчитать смету</Button>
            <Button kind="text" onClick={() => { setComposer(undefined); setPlan(undefined); }}>Отмена</Button>
          </div>
        </fieldset>
        {plan && !plan.full && <p className="notice">Уточните площадь и вид уборки, чтобы рассчитать смету.</p>}
        {plan?.full && <div className="quote manager-reveal">
          <strong>Полный заказ · {money(plan.full.total)}</strong>
          <EstimateLines estimate={plan.full} />
          {plan.overBy > 0 && <p>Выше бюджета на {money(plan.overBy)}. Клиент увидит это перед подтверждением.</p>}
          <Button disabled={busy} onClick={() => void change("publish_estimate", { intent, choice: "full" }, composer)}>Создать ссылку на полный заказ</Button>
        </div>}
        {plan?.fit && <div className="quote manager-reveal">
          <strong>Вариант в бюджете · {money(plan.fit.total)}</strong>
          <EstimateLines estimate={plan.fit} />
          <Button kind="primary" disabled={busy} onClick={() => void change("publish_estimate", { intent, choice: "fit" }, composer)}>Создать ссылку на смету в бюджете</Button>
        </div>}
      </form>}
      {offer && <div className="order-sub">
        <h4>Смета по ссылке · версия {offer.revision}</h4>
        <p className="muted">{approved?.revision === offer.revision ? "Клиент подтвердил эту версию." : "Ждёт подтверждения клиента. Ссылка действует 7 дней."}</p>
        <EstimateLines estimate={offer.estimate} />
        <div className="controls">
          <a className="button secondary" href={link} target="_blank" rel="noreferrer">Открыть смету клиента</a>
          <Button onClick={() => void copy(link)}>Скопировать ссылку</Button>
        </div>
      </div>}
      {approved && <div className="order-sub">
        <h4>Последняя подтверждённая смета · версия {approved.revision}</h4>
        <p className="muted">Подтвердил клиент по ссылке · {timestamp(approved.at)}</p>
        <EstimateLines estimate={approved.estimate} />
        {approved.estimate.tariffVersion && <p className="muted">Прайс {approved.estimate.tariffVersion}
          {approved.estimate.oven && ` · Правило духовки ${approved.estimate.oven.version}`}</p>}
      </div>}
      {order && order.confirmations.length > 1 && <details className="order-sub">
        <summary>Предыдущие подтверждённые версии</summary>
        {order.confirmations.slice(0, -1).reverse().map((entry) => <div key={entry.revision}>
          <h4>Версия {entry.revision} · {timestamp(entry.at)}</h4><EstimateLines estimate={entry.estimate} />
        </div>)}
      </details>}
      {order && <div className="order-sub" id="dispatch">
        <h4>Задание бригаде и счёт</h4>
        {assignment ? <p className="muted">
          {kinds[assignment.kind]}, {assignment.area} м² · окон {assignment.windows} · задание {money(assignment.total)}.
          {!!assignment.ovens && ` Духовок: ${assignment.ovens}.`}
          {extraScope.map((line) => line.code && !!assignment.extraCounts?.[line.code] &&
            ` ${line.label}: ${assignment.extraCounts[line.code]} ${line.unit}.`)}
          {assignment.invoice == null ? " Сумма счёта пока не внесена." : ` Счёт ${money(assignment.invoice)}.`}
        </p> : <p className="muted">Задание ещё не передано.</p>}
        {check && <div className="order-check-result">
          <AuditStatus audit={check} />
          {check.notes.length ? <ul>{check.notes.map((note) => <li key={note}>{note}</li>)}</ul> : <p>Задание соответствует подтверждённой смете.</p>}
          {check.windowDelta !== 0 && <p>Разница по окнам · {check.windowDelta > 0 ? "+" : ""}{check.windowDelta} шт.</p>}
          {!!check.ovenDelta && <p>Разница по духовкам · {check.ovenDelta > 0 ? "+" : ""}{check.ovenDelta} шт.</p>}
          {check.totalDelta !== 0 && <p>Разница по заданию · {signedMoney(check.totalDelta)}</p>}
          {check.invoiceDelta != null && check.invoiceDelta !== 0 && <p>Разница по счёту · {signedMoney(check.invoiceDelta)}</p>}
        </div>}
        {canEdit && editAssignment === undefined && <div className="controls">
          <Button disabled={busy} onClick={startAssignment}>Указать переданное задание</Button>
          {check?.assignmentMismatch && <Button kind="primary" disabled={busy}
            onClick={() => void change("sync_assignment", {})}>Обновить задание по смете</Button>}
        </div>}
        {editAssignment !== undefined && draftAssignment && <form onSubmit={saveAssignment} className="order-sub manager-reveal">
          <h4>Фактические данные перед выездом</h4>
          <div className="input-grid">
            <label className="label"><span>Вид уборки в задании</span><select required value={draftAssignment.kind}
              onChange={(event) => setDraftAssignment({ ...draftAssignment, kind: event.target.value })}>
              <option value="">Выберите</option>{Object.entries(kinds).map(([key, value]) => <option key={key} value={key}>{value}</option>)}
            </select></label>
            <label className="label"><span>Площадь в задании</span><input type="number" step="0.01" min={1} max={1000} required
              value={draftAssignment.area} onChange={(event) => setDraftAssignment({ ...draftAssignment, area: event.target.value })} /></label>
            <label className="label"><span>Окон в задании</span><input type="number" min={0} max={30} required
              value={draftAssignment.windows} onChange={(event) => setDraftAssignment({ ...draftAssignment, windows: Number(event.target.value) })} /></label>
            {(lead.oven || lead.extras?.some((extra) => extra.code === "oven_inside")) && <label className="label"><span>Духовок в задании</span><input type="number" min={0} max={100} required
              value={draftAssignment.ovens ?? 0} onChange={(event) => setDraftAssignment({ ...draftAssignment, ovens: Number(event.target.value) })} /></label>}
            {extraScope.map((line) => {
              const code = line.code!;
              return <label key={code} className="label"><span>{line.label} в задании</span><input type="number" min={0} max={100} required
                value={draftAssignment.extraCounts?.[code] ?? 0} onChange={(event) => setDraftAssignment({
                  ...draftAssignment, extraCounts: { ...draftAssignment.extraCounts, [code]: Number(event.target.value) },
                })} /></label>;
            })}
            <label className="label"><span>Сумма в задании, ₽</span><input type="number" min={0} max={maxOrderRubles} step="0.01" required
              value={draftAssignment.total / 100} onChange={(event) => setDraftAssignment({ ...draftAssignment, total: Math.round(Number(event.target.value) * 100) })} /></label>
            <label className="label"><span>Сумма счёта, ₽</span><input ref={invoiceInput} type="number" min={0} max={maxOrderRubles} step="0.01"
              value={draftAssignment.invoice == null ? "" : draftAssignment.invoice / 100} onChange={(event) =>
                setDraftAssignment({ ...draftAssignment, invoice: event.target.value ? Math.round(Number(event.target.value) * 100) : null })} /></label>
          </div>
          <div className="controls"><Button type="submit" kind="primary" disabled={busy}>Сохранить задание</Button>
            <Button disabled={busy} onClick={() => setEditAssignment(undefined)}>Отмена</Button></div>
        </form>}
      </div>}
      {(deferred || activeRepeat) && <div className="order-sub" id="deferred-work">
        <h4>Отложенные работы</h4>
        {!!deferred?.windows && <p className="muted">Мойка окон · {deferred.windows} шт.</p>}
        {deferred?.oven && <p className="muted">Мытьё духовки изнутри · {deferred.oven.count} шт.</p>}
        {deferred?.extras?.filter((line) => line.code !== "oven_inside").map((line) =>
          <p key={line.code} className="muted">{line.label} · {line.count} {line.unit}</p>)}
        {deferred && <p className="muted">{deferred.booked ? `Повторный визит назначен на ${readableDate(deferred.booked)}.`
          : deferred.reminder ? `Клиент согласился на напоминание ${readableDate(deferred.reminder)}.` : "Согласие на напоминание отсутствует."}</p>}
        {canEdit && !repeat && (activeRepeat || (deferred?.reminder && !deferred.booked)) &&
          <Button disabled={busy} onClick={() => void prepareRepeat()}>
            {activeRepeat ? "Управлять повторным выездом" : "Подготовить повторное предложение"}
          </Button>}
        {repeat && <div className="repeat-offer">
          {!!repeat.windows && <p>Мойка окон · {repeat.windows} шт. × {money(repeat.rate)}</p>}
          {repeat.extras?.map((extra) => <p key={extra.code}>{extra.label || "Мытьё духовки"} · {extra.count} × {money(extra.rate)}</p>)}
          <p>Итого за повторный выезд · <strong>{money(repeat.total)}</strong></p>
          <Button onClick={() => void copy(`Здравствуйте, ${lead.customer}! Вы просили напомнить об отложенных работах. Смета на повторный выезд — ${money(repeat.total)}. На какой день вам удобно?`)}>Скопировать предложение</Button>
          {repeat.crm ? <VisitPicker key={`${lead.id}-repeat`} managerPath={`/manager/leads/${lead.id}/repeat/visit`}
            repeatTotal={repeat.total} onChange={() => { void api<Lead>(`/manager/leads/${lead.id}`).then(onUpdate).catch(onReload); }} />
            : <form className="manager-reveal" onSubmit={(event) => {
          event.preventDefault();
          void change("book_repeat", { repeatDate, repeatRate: repeat.rate });
        }}>
          <label className="label order-date"><span>Согласованная дата повторного визита</span>
            <input type="date" min={repeat.today} required value={repeatDate} onChange={(event) => setRepeatDate(event.target.value)} />
          </label>
          <div className="controls"><Button type="submit" kind="primary" disabled={busy}>Зафиксировать повторную запись</Button></div>
        </form>}
        </div>}
      </div>}
      {!!order?.bookings?.length && <div className="order-sub"><h4>Повторные визиты</h4><ul>
        {order.bookings.map((item, index) => <li key={index}>{readableDate(item.day)} · {money(item.total ?? item.windows * item.rate)}
          {item.visit && ` · ${item.visit.slot.crew}`}{item.cancelled && " · отменён"}</li>)}
      </ul></div>}
    </SmoothRegion>
  </section>;
}
