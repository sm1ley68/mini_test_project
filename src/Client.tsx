import { useEffect, useRef, useState, type FormEvent } from "react";
import { api, display, leadNumber, message, type Analysis, type BudgetPlan, type Option, type OrderIntent, type Quote, type Receipt, type Service } from "./api";
import { Alert, Button, FieldInput, Price, origin } from "./components";
import { BudgetFields, BudgetOptions, budgetExample, emptyIntent } from "./Budget";
import { focusWithoutJump, SmoothRegion, UpdateIndicator } from "./motion";

type Stage = "request" | "review" | "done";
const steps: [Stage, string][] = [["request", "Запрос"], ["review", "Уточнение и проверка"], ["done", "Отправка"]];

function currentQuote(service: Service, values: Record<string, string>): Quote | null {
  const area = (values.area ?? "").trim().replace(",", ".");
  if (service.policy !== "area" || !/^\d+(?:\.\d{1,2})?$/.test(area)) return null;
  const quantity = Number(area);
  const rate = service.rates[values.kind];
  return quantity >= 1 && quantity <= 1000 && rate > 0
    ? { area, rate, total: Math.round(Math.round(quantity * 100) * rate / 100) }
    : null;
}

export function Client({ service, services }: { service: Service; services: Service[] }) {
  const [text, setText] = useState("");
  const [stage, setStage] = useState<Stage>("request");
  const [analysis, setAnalysis] = useState<Analysis>();
  const [values, setValues] = useState<Record<string, string>>({});
  const [customer, setCustomer] = useState("");
  const [contact, setContact] = useState("");
  const [receipt, setReceipt] = useState<Receipt>();
  const [intent, setIntent] = useState<OrderIntent>();
  const [plan, setPlan] = useState<BudgetPlan>();
  const [choice, setChoice] = useState<Option | "">("");
  const [planning, setPlanning] = useState(false);
  const [planError, setPlanError] = useState("");
  const planVersion = useRef(0);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const heading = useRef<HTMLHeadingElement>(null);
  const textarea = useRef<HTMLTextAreaElement>(null);
  const previousStage = useRef<Stage>("request");

  useEffect(() => {
    if (previousStage.current !== stage) focusWithoutJump(heading.current);
    previousStage.current = stage;
  }, [stage]);

  const selected = analysis?.service ?? service;
  const missing = selected.fields.filter((field) => field.required && !values[field.key]?.trim());
  const toAsk = selected.fields.filter((field) => field.required && !analysis?.fields[field.key]?.value);
  const optional = selected.fields.filter((field) => !toAsk.includes(field));
  const suggested = selected.fields.filter((field) => values[field.key]?.trim());

  async function analyze(manual = false) {
    if (busy) return;
    if (!manual && text.trim().length < 4) {
      setError("Опишите задачу хотя бы в нескольких словах.");
      textarea.current?.focus();
      return;
    }
    setBusy(true);
    setError("");
    try {
      const result = await api<Analysis>(`/services/${service.id}/analysis`, "POST", { text, manual });
      setAnalysis(result);
      setIntent(result.intent);
      setValues(Object.fromEntries(Object.entries(result.fields).map(([key, entry]) => [key, entry.value])));
      setStage("review");
    } catch (reason) {
      setError(message(reason));
    } finally {
      setBusy(false);
    }
  }

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!analysis || busy || planning) return;
    setBusy(true);
    setError("");
    try {
      setReceipt(await api<Receipt>("/leads", "POST", { analysisId: analysis.id, values, customer, contact, intent, selection: choice }));
      setStage("done");
    } catch (reason) {
      setError(message(reason));
    } finally {
      setBusy(false);
    }
  }

  function resetPlan() {
    planVersion.current++;
    setPlan(undefined);
    setChoice("");
    setPlanError("");
  }

  function fieldChanged(key: string, value: string) {
    setValues((old) => ({ ...old, [key]: value }));
    if (key === "area" || key === "kind") resetPlan();
  }

  async function calculate() {
    if (!analysis || !intent || planning) return;
    const revision = ++planVersion.current;
    setPlanning(true);
    setPlanError("");
    setChoice("");
    try {
      const result = await api<BudgetPlan>(`/analyses/${analysis.id}/budget`, "POST", { intent, values });
      if (revision === planVersion.current) setPlan(result);
    } catch (reason) {
      if (revision === planVersion.current) {
        setPlan(undefined);
        setPlanError(message(reason));
      }
    } finally {
      setPlanning(false);
    }
  }

  function startOver(clear: boolean) {
    setStage("request");
    setError("");
    setAnalysis(undefined);
    setIntent(undefined);
    resetPlan();
    setValues({});
    setReceipt(undefined);
    if (clear) {
      setText("");
      setCustomer("");
      setContact("");
    }
  }

  return <>
    <header className="page-head">
      <div>
        <p className="context">Оформление заявки</p>
        <h1>{service.name}</h1>
        <p>{service.description}</p>
      </div>
      <nav className="service-switch" aria-label="Услуги">
        {services.map((item) => <a
          className={item.id === service.id ? "choice active" : "choice"}
          key={item.id} href={`/request/${item.id}`} aria-current={item.id === service.id ? "page" : undefined}
        >{item.id === "cleaning" ? "Клининг" : "Ремонт техники"}</a>)}
      </nav>
    </header>
    <div className="client-grid">
      <section className="panel pad manual-intake">
        {(busy || planning) && <UpdateIndicator>Обновляем заявку…</UpdateIndicator>}
        <ol className="steps" aria-label="Этапы заявки">
          {steps.map(([key, label]) => <li key={key} aria-current={key === stage ? "step" : undefined}>{label}</li>)}
        </ol>
        <SmoothRegion className="manual-stage">
          <Alert text={error} />
          {stage === "request" && <form onSubmit={(event) => { event.preventDefault(); void analyze(); }}>
            <h2 tabIndex={-1} ref={heading}>Что нужно сделать?</h2>
            <p className="muted">Опишите задачу своими словами. Телефон или почту можно будет указать отдельно.</p>
            <label className="label">
              <span>Ваш запрос</span>
              <textarea required minLength={4} maxLength={2400} ref={textarea} value={text}
                onChange={(event) => setText(event.target.value)}
                placeholder={service.id === "cleaning" ? "Нужна уборка после ремонта…" : "Стиральная машина перестала сливать воду…"} />
            </label>
            <div className="controls">
              <Button kind="primary" type="submit" disabled={busy}>Разобрать запрос</Button>
              <Button disabled={busy} onClick={() => { setText(service.example); textarea.current?.focus(); }}>Подставить пример</Button>
              <Button kind="text" disabled={busy} onClick={() => void analyze(true)}>Заполнить вручную</Button>
              {service.id === "cleaning" && <Button kind="text" disabled={busy} onClick={() => {
                setText(budgetExample); textarea.current?.focus();
              }}>Пример с бюджетом</Button>}
            </div>
          </form>}
          {stage === "review" && analysis && <form onSubmit={submit}>
            <h2 tabIndex={-1} ref={heading}>Проверьте заявку</h2>
            <p className="muted">
              {analysis.mode === "fallback"
                ? "ИИ сейчас недоступен. Мы выполнили локальный разбор, проверьте параметры перед отправкой."
                : "Уточните недостающие данные и оставьте контакт. Дату визита подтвердит менеджер."}
            </p>
            {toAsk.length > 0 && <div className="input-grid">
              {toAsk.map((field) => <FieldInput key={field.key} field={field} date={analysis.date}
                value={values[field.key] ?? ""} onChange={(value) => fieldChanged(field.key, value)} />)}
            </div>}
            {optional.length > 0 && <details className="source edit-detected">
              <summary>{toAsk.length ? "Исправить найденное или добавить детали" : "Изменить параметры заявки"}</summary>
              <div className="input-grid">
                {optional.map((field) => <FieldInput key={field.key} field={field} date={analysis.date}
                  value={values[field.key] ?? ""} detail={origin(analysis.fields[field.key])}
                  onChange={(value) => fieldChanged(field.key, value)} />)}
              </div>
            </details>}
            {selected.id === "cleaning" && <section className="order-box" aria-label="Смета под бюджет">
              <h3>Смета под бюджет</h3>
              {intent ? <>
                <p className="muted">Укажите предельную сумму и сколько окон обязательно помыть за этот визит.</p>
                <fieldset disabled={planning || busy}>
                  <BudgetFields intent={intent} onChange={(updated) => { setIntent(updated); resetPlan(); }} />
                </fieldset>
                <Alert text={planError} />
                <div className="controls">
                  <Button disabled={planning || busy} onClick={() => void calculate()}>Рассчитать варианты</Button>
                  <Button kind="text" disabled={planning || busy} onClick={() => { setIntent(undefined); resetPlan(); }}>Убрать подбор</Button>
                </div>
                {plan && <BudgetOptions plan={plan} intent={intent} choice={choice} onChoose={setChoice} />}
              </> : <Button onClick={() => setIntent(emptyIntent)}>Добавить бюджет и окна</Button>}
            </section>}
            <div className="input-grid contacts">
              <label className="label"><span>Как к вам обращаться</span>
                <input autoComplete="name" required minLength={2} maxLength={80}
                  value={customer} onChange={(event) => setCustomer(event.target.value)} />
              </label>
              <label className="label"><span>Телефон или почта</span>
                <input required minLength={5} maxLength={120} value={contact}
                  onChange={(event) => setContact(event.target.value)} placeholder="+7… или name@example.ru" />
              </label>
            </div>
            {missing.length > 0 && <p className="notice">Можно отправить заявку с пропусками. Менеджер сможет уточнить детали по вашему контакту.</p>}
            <div className="controls">
              <Button type="submit" kind="primary" disabled={busy || planning}>
                {missing.length ? "Передать на уточнение" : "Передать менеджеру"}
              </Button>
              <Button kind="text" disabled={busy} onClick={() => startOver(false)}>Изменить запрос</Button>
            </div>
          </form>}
          {stage === "done" && receipt && <div className="receipt">
            <span className="status good">В очереди</span>
            <h2 tabIndex={-1} ref={heading}>Заявка {leadNumber(receipt.number)} передана</h2>
            <p className="muted">{receipt.ready
              ? "Менеджер получил параметры и свяжется с вами для подтверждения."
              : "Менеджер получил запрос и свяжется с вами, чтобы уточнить детали."}</p>
            <div className="controls"><Button onClick={() => startOver(true)}>Новая заявка</Button></div>
          </div>}
        </SmoothRegion>
      </section>
      <aside className="panel pad client-side" aria-label="Параметры заявки">
        <SmoothRegion>
          <h2>{stage === "request" ? "Что будет в заявке" : "Что уже известно"}</h2>
          {stage === "request" ? <ul className="field-list">
            {service.fields.map((field) => <li key={field.key}><strong>{field.label}</strong><span>{field.required ? "Обязательно" : "По желанию"}</span></li>)}
          </ul> : <>
            {suggested.length > 0 ? <ul className="field-list">{suggested.map((field) =>
              <li key={field.key}><strong>{field.label}</strong><span>{display(field, values[field.key])}</span></li>)}
            </ul> : <p className="muted">Здесь появятся параметры заказа.</p>}
            <Price service={selected} quote={currentQuote(selected, values)} baseOnly={!!intent} />
          </>}
          {stage === "request" && <p className="muted side-note">{service.policy === "area" ? "Покажем ориентир по цене до отправки заявки." : "Мастер подтвердит цену после диагностики."}</p>}
        </SmoothRegion>
      </aside>
    </div>
  </>;
}
