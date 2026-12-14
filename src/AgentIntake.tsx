import { useEffect, useRef, useState, type FormEvent } from "react";
import { api, ApiError, leadNumber, message, money, type Estimate, type ExtraLine, type Service } from "./api";
import { EstimateLines } from "./Budget";
import { Alert, Button, CustomerAction } from "./components";
import { focusWithoutJump, SmoothRegion, UpdateIndicator } from "./motion";
import { VisitPicker } from "./VisitBooking";

type Step = "kind" | "area" | "window_count" | "window_choice" | "oven_type" | "oven_count" | "oven_choice"
  | "extra_variant" | "extra_count" | "extra_choice"
  | "date" | "address" | "device" | "model" | "symptom" | "contact" | "confirm" | "handoff" | "done";

type Chat = {
  id: string;
  version: number;
  request: string;
  messages: { role: "agent" | "client"; text: string }[];
  prompt: {
    step: Step;
    text: string;
    options?: { label: string; value: string }[];
    estimate?: Estimate;
    remaining?: number;
    deferredOvens?: number;
    deferredExtras?: ExtraLine[];
    fullTotal?: number;
    reviewReason?: string;
  };
  today: string;
  defaultReminder: string;
  number?: number;
  estimateToken?: string;
  repeatDate?: string;
};

type Turn = {
  action: "answer" | "revise" | "confirm" | "handoff" | "manual_help";
  value?: string;
  name?: string;
  contact?: string;
  reminder?: string;
};

const storageKey = "vhodjashie:active-chat";
const cleaningExample = "Здравствуйте! Ремонт на днях закончили, в квартире везде строительная пыль. Нужно убрать 70 квадратов и помыть окна. Можно уложиться в 15 тысяч?";
const inputLabels: Partial<Record<Step, string>> = {
  area: "Площадь, м²", window_count: "Количество окон", date: "Желаемая дата визита", address: "Адрес уборки",
  model: "Марка и модель", symptom: "Что случилось с устройством", oven_count: "Количество духовок", extra_count: "Количество",
};
const manualHelpSteps: Step[] = ["kind", "area", "date", "address", "window_count", "oven_type", "oven_count", "extra_variant", "extra_count"];

function savedChat(service: string, id?: string) {
  const key = `${storageKey}:${service}`;
  try {
    if (id === undefined) return sessionStorage.getItem(key);
    if (id) sessionStorage.setItem(key, id);
    else sessionStorage.removeItem(key);
  } catch {
    // The conversation can run in browser contexts that restrict storage.
  }
  return null;
}

export function AgentIntake({ service }: { service: Service }) {
  const cleaning = service.id === "cleaning";
  const [chat, setChat] = useState<Chat>();
  const [text, setText] = useState("");
  const [value, setValue] = useState("");
  const [name, setName] = useState("");
  const [contact, setContact] = useState("");
  const [reminder, setReminder] = useState("");
  const [consent, setConsent] = useState(false);
  const [revising, setRevising] = useState(false);
  const [revisionText, setRevisionText] = useState("");
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const promptHeading = useRef<HTMLHeadingElement>(null);

  useEffect(() => {
    const id = savedChat(service.id);
    if (!id) { setLoading(false); return; }
    let active = true;
    api<Chat>(`/agent/chats/${id}`).then((result) => {
      if (active) update(result);
    }).catch((failure) => {
      if (!active) return;
      if (failure instanceof ApiError && failure.status === 404) savedChat(service.id, "");
      else setError(message(failure));
    }).finally(() => { if (active) setLoading(false); });
    return () => { active = false; };
  }, [service.id]);

  useEffect(() => {
    if (chat?.version && chat.version > 1) focusWithoutJump(promptHeading.current);
  }, [chat?.version]);

  function update(result: Chat) {
    savedChat(service.id, result.id);
    setChat(result);
    setValue("");
    setRevising(false);
    setError("");
    setReminder(result.defaultReminder);
    setConsent(false);
  }

  async function start(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy) return;
    setBusy(true);
    setError("");
    try {
      update(await api<Chat>("/agent/chats", "POST", { text, serviceId: service.id }));
    } catch (reason) { setError(message(reason)); }
    finally { setBusy(false); }
  }

  async function turn(input: Turn) {
    if (!chat || busy) return;
    setBusy(true);
    setError("");
    try {
      update(await api<Chat>(`/agent/chats/${chat.id}/turn`, "POST", { version: chat.version, ...input }));
    } catch (reason) {
      if (reason instanceof ApiError && reason.status === 409) {
        try {
          update(await api<Chat>(`/agent/chats/${chat.id}`));
          setError("Диалог уже обновился. Проверьте текущий шаг.");
        } catch { setError(message(reason)); }
      } else setError(message(reason));
    } finally { setBusy(false); }
  }

  function reset() {
    savedChat(service.id, "");
    setChat(undefined);
    setText("");
    setError("");
    setName("");
    setContact("");
    setConsent(false);
  }

  const prompt = chat?.prompt;
  const inputLabel = prompt && inputLabels[prompt.step];
  const quantityStep = prompt && (prompt.step === "extra_count" || prompt.step === "oven_count");

  return <>
    <header className={`page-head agent-page-head${chat ? " is-active" : ""}`}>
      <div><p className="context">Оформление заявки</p><h1>{service.name}</h1>
        <p>{cleaning ? "Опишите задачу в диалоге. Помощник уточнит детали и рассчитает смету." : "Помощник уточнит, какое устройство сломалось, и передаст данные мастеру."}</p></div>
      <nav className="service-switch" aria-label="Услуги">
        <a className={cleaning ? "choice active" : "choice"} href="/request/cleaning" aria-current={cleaning ? "page" : undefined}>Клининг</a>
        <a className={cleaning ? "choice" : "choice active"} href="/request/repair" aria-current={cleaning ? undefined : "page"}>Ремонт техники</a>
      </nav>
    </header>
    <div className="agent-layout">
      <section className="panel pad agent-dialog" aria-label="Диалог с помощником">
        {busy && <UpdateIndicator>Помощник обрабатывает запрос…</UpdateIndicator>}
        <SmoothRegion>
          <Alert text={error} />
          {loading && <p className="muted motion-pending" role="status">Загружаем диалог…</p>}
          {!loading && !chat && <form onSubmit={start}>
            <div className="agent-message agent-message-bot agent-current">
              <h2>Что нужно сделать?</h2>
              <p>{cleaning ? "Напишите, какая уборка нужна и что для вас важно. Например, укажите площадь, окна или бюджет."
                : "Напишите, что произошло с устройством. Если знаете модель, добавьте её в запрос."}</p>
            </div>
            <label className="label"><span>Ваш запрос</span>
              <textarea required minLength={4} maxLength={2400} disabled={busy}
                value={text} onChange={(event) => setText(event.target.value)} />
            </label>
            <div className="controls">
              <Button type="submit" kind="primary" disabled={busy}>Отправить помощнику</Button>
              <Button disabled={busy} onClick={() => setText(cleaning ? cleaningExample : service.example)}>Подставить пример</Button>
            </div>
          </form>}
          {chat && prompt && <>
            <div className="agent-message agent-message-bot agent-current agent-stage" key={`prompt-${chat.version}`}>
              <span>{chat.number ? `Заявка ${leadNumber(chat.number)}` : "Помощник"}</span>
              <h2 tabIndex={-1} ref={promptHeading}>{prompt.text}</h2>
              {prompt.estimate && <div className="agent-estimate">
                {prompt.step === "done" ? <strong className="agent-total">{money(prompt.estimate.total)}</strong> : <>
                  {prompt.fullTotal && prompt.fullTotal > prompt.estimate.total
                    ? <p className="agent-budget-comparison">Полный заказ · {money(prompt.fullTotal)}. Вариант в бюджете · {money(prompt.estimate.total)}.</p> : null}
                  <EstimateLines estimate={prompt.estimate} />
                </>}
                {!!prompt.remaining && <p>{prompt.step === "done" ? "Отложенные окна" : "Отложим окна"} · {prompt.remaining} шт.</p>}
                {!!prompt.deferredOvens && <p>Отложим мытьё духовки · {prompt.deferredOvens} шт.</p>}
                {prompt.deferredExtras?.filter((extra) => extra.code !== "oven_inside").map((extra) =>
                  <p key={extra.code}>Отложим · {extra.label} · {extra.count} {extra.unit}</p>)}
              </div>}
              {chat.estimateToken && <a className="button secondary estimate-shortcut" href={`/estimate/${chat.estimateToken}`}>Открыть смету</a>}
              {chat.repeatDate && <p className="visit-explanation">Повторный выезд · {chat.repeatDate.split("-").reverse().join(".")}</p>}
            </div>

            {chat.estimateToken && <VisitPicker key={chat.estimateToken} token={chat.estimateToken} />}

            {!revising && prompt.options && <div className="controls">
              {prompt.options.map((option) => <Button key={option.value} disabled={busy}
                onClick={() => void turn({ action: "answer", value: option.value })}>{option.label}</Button>)}
            </div>}

            {!revising && inputLabel && <form onSubmit={(event) => { event.preventDefault(); void turn({ action: "answer", value }); }}>
              <label className="label">
                <span>{inputLabel}</span>
                <input
                  required value={value} onChange={(event) => setValue(event.target.value)}
                  type={prompt.step === "date" ? "date" : quantityStep || prompt.step === "area" || prompt.step === "window_count" ? "number" : "text"}
                  step={prompt.step === "area" ? "0.01" : "1"}
                  min={prompt.step === "date" ? chat.today : prompt.step === "area" || quantityStep ? "1" : "0"}
                  max={prompt.step === "area" ? "1000" : quantityStep ? "100" : prompt.step === "window_count" ? "30" : undefined}
                  maxLength={200} disabled={busy}
                />
              </label>
              <div className="controls"><Button type="submit" kind="primary" disabled={busy}>Ответить</Button></div>
            </form>}

            {!revising && prompt.step === "contact" && <form onSubmit={(event) => {
              event.preventDefault();
              void turn({ action: "answer", name, contact });
            }}>
              <div className="input-grid">
                <label className="label"><span>Как к вам обращаться</span><input
                  value={name} onChange={(event) => setName(event.target.value)} autoComplete="name" required minLength={2} maxLength={80} disabled={busy} /></label>
                <label className="label"><span>Телефон или почта</span><input
                  value={contact} onChange={(event) => setContact(event.target.value)} required minLength={5} maxLength={120} disabled={busy} /></label>
              </div>
              <div className="controls"><Button type="submit" kind="primary" disabled={busy}>Продолжить</Button></div>
            </form>}

            {!revising && prompt.step === "confirm" && prompt.estimate && <form onSubmit={(event) => {
              event.preventDefault();
              void turn({ action: "confirm", reminder: consent ? reminder : "" });
            }}>
              {(!!prompt.remaining || !!prompt.deferredOvens || !!prompt.deferredExtras?.length) && <>
                <label className="order-check"><input type="checkbox" checked={consent} disabled={busy}
                  onChange={(event) => setConsent(event.target.checked)} />
                  {prompt.remaining && !prompt.deferredOvens && !prompt.deferredExtras?.length ? "Напомнить про оставшиеся окна" : "Напомнить про отложенные работы"}</label>
                {consent && <label className="label order-date"><span>Дата напоминания</span>
                  <input type="date" min={chat.today} required value={reminder} disabled={busy}
                    onChange={(event) => setReminder(event.target.value)} /></label>}
              </>}
              <CustomerAction label="Подтвердить смету" caption="Сумма сметы" detail={money(prompt.estimate.total)} disabled={busy} />
            </form>}
            {!revising && prompt.step === "handoff" && <div className="controls">
              <Button kind="primary" disabled={busy} onClick={() => void turn({ action: "handoff" })}>Передать менеджеру</Button>
            </div>}
            {!revising && manualHelpSteps.includes(prompt.step) && <div className="controls">
              <Button kind="text" disabled={busy} onClick={() => void turn({ action: "manual_help" })}>Нужна помощь менеджера</Button>
            </div>}
            {prompt.step === "done"
              ? <div className="controls">
                <Button onClick={reset}>Новая заявка</Button>
              </div>
              : revising ? <form className="agent-revise" onSubmit={(event) => {
                event.preventDefault();
                void turn({ action: "revise", value: revisionText });
              }}>
                <label className="label"><span>Обновлённый запрос</span><textarea
                  required minLength={4} maxLength={2400} value={revisionText}
                  onChange={(event) => setRevisionText(event.target.value)} disabled={busy} /></label>
                <div className="controls">
                  <Button type="submit" kind="primary" disabled={busy}>Пересчитать по новому запросу</Button>
                  <Button kind="text" disabled={busy} onClick={() => setRevising(false)}>Отмена</Button>
                </div>
              </form> : <div className="controls">
                <Button kind="text" disabled={busy} onClick={() => { setRevisionText(chat.request); setRevising(true); }}>Изменить запрос</Button>
              </div>}
            {chat.messages.length > 0 && <details className="agent-history source">
              <summary>Переписка</summary>
              <div className="agent-thread" aria-label="Переписка">
                {chat.messages.map((entry, index) => <div key={index} className={`agent-message ${entry.role === "agent" ? "agent-message-bot" : "agent-message-client"}`}>
                  <span>{entry.role === "agent" ? "Помощник" : "Вы"}</span><p>{entry.text}</p>
                </div>)}
              </div>
            </details>}
          </>}
        </SmoothRegion>
      </section>
      <aside className="panel pad client-side" aria-label="Условия">
        <h2>Как согласуем заказ</h2>
        <ol className="agent-checklist">
          <li>{cleaning ? "Уточним состав работ." : "Уточним устройство и симптомы."}</li>
          <li>{cleaning ? "Покажем цену перед подтверждением." : "Передадим заявку мастеру."}</li>
          <li>{cleaning ? "Предложим свободное время выезда." : "Мастер согласует цену после диагностики."}</li>
        </ol>
        <a className="button text" href={`/request/${service.id}?form=1`}>Оформить через форму</a>
      </aside>
    </div>
  </>;
}
