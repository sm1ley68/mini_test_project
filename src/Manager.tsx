import { useEffect, useLayoutEffect, useRef, useState, type FormEvent } from "react";
import { api, ApiError, display, leadNumber, message, money, timestamp, type Lead, type LeadAction, type AuditRow } from "./api";
import { Alert, Button, FieldInput, Price, origin } from "./components";
import { AuditReport, OrderWorkspace, type OrderWorkspaceActions } from "./OrderWorkspace";
import { ManagerVisit } from "./VisitBooking";

type Filter = "all" | "ready" | "review" | "approved" | "accepted" | "closed";
type LeadState = Exclude<Filter, "all" | "approved">;
const filters: Record<Filter, string> = { all: "Все", ready: "Готовы", review: "Нужно решение", approved: "Смета согласована", accepted: "В работе", closed: "Закрыты" };
const eventLabels: Record<Lead["events"][number]["action"], string> = {
  submitted: "Заявка получена", edit: "Параметры уточнены", accept: "Взята в работу",
  clarify: "Запрошено уточнение", close: "Закрыта", reopen: "Возвращена в очередь",
  publish_estimate: "Создана ссылка на смету", auto_estimate: "Сервис подготовил смету автоматически", estimate_confirmed: "Клиент подтвердил смету",
  record_assignment: "Записано переданное задание", sync_assignment: "Задание обновлено по смете",
  book_repeat: "Зафиксирован повторный визит",
};
const deskTabs = { actions: "Действия", estimate: "Смета", sources: "Источники" };
const linkedLead = new URLSearchParams(location.search).get("lead") ?? "";
const motionAllowed = () => window.matchMedia("(prefers-reduced-motion: no-preference)").matches;
const settle = "cubic-bezier(.16, 1, .3, 1)";
type DeskTab = keyof typeof deskTabs;
const modeLabels = {
  polza: "Разбор через Polza.ai", rules: "Локальный разбор", manual: "Ручной ввод", fallback: "Локальный разбор при сбое ИИ",
};

function leadState(lead: Lead): LeadState {
  if (lead.status === "accepted" || lead.status === "closed") return lead.status;
  return lead.summary.ready ? "ready" : "review";
}

function Status({ lead }: { lead: Lead }) {
  const state = leadState(lead);
  const title = lead.status === "waiting" ? "Ждёт ответа" : {
    ready: "Готова к работе", review: "Нужно уточнить", accepted: "В работе", closed: "Закрыта",
  }[state];
  return <span className={`status ${state === "ready" ? "good" : state === "review" ? "wait" : ""}`}>{title}</span>;
}

function currentConfirmed(lead: Lead) {
  const revision = lead.order?.offer?.revision;
  return revision !== undefined && lead.order?.confirmations.at(-1)?.revision === revision;
}

function needsManager(lead: Lead) {
  return lead.status !== "closed" && (lead.orderCheck?.status === "mismatch" ||
    (!lead.order?.offer && (!!lead.managerReason || !lead.summary.ready)));
}

function matchesFilter(lead: Lead, filter: Filter) {
  if (filter === "all") return true;
  if (filter === "approved") return lead.status !== "closed" && currentConfirmed(lead);
  if (filter === "review") return needsManager(lead);
  return leadState(lead) === filter;
}

function QueueStatus({ lead }: { lead: Lead }) {
  const check = lead.orderCheck;
  if (lead.status !== "closed" && check?.status === "mismatch") {
    return <span className="status wait">Есть расхождение</span>;
  }
  if (lead.status !== "closed" && currentConfirmed(lead) && lead.autoConfirmed) {
    return <span className="status good">Смета согласована</span>;
  }
  if (lead.status !== "closed" && check?.status === "match") {
    return <span className="status good">Сверено</span>;
  }
  if (lead.status !== "closed" && lead.order?.offer && check?.status === "review") {
    return <span className="status waiting">Ждёт подтверждения</span>;
  }
  if (lead.status !== "closed" && lead.managerReason) return <span className="status wait">Нужно решение</span>;
  return <Status lead={lead} />;
}

function missingLabels(lead: Lead) {
  return lead.service.fields.filter((field) => lead.summary.missing.includes(field.key)).map((field) => field.label);
}

function nextStep(lead: Lead) {
  if (lead.status === "closed") return "Заявка закрыта.";
  if (!lead.order?.offer && lead.managerReason) return lead.managerReason;
  if (!lead.summary.ready) return "Уточнить у клиента: " + missingLabels(lead).join(", ").toLowerCase() + ".";
  if (lead.order) {
    if (lead.orderCheck?.status === "mismatch") return "Сверить задание и счёт с подтверждённой сметой.";
    if (!lead.order.offer) {
      if (lead.orderPlan?.overBy && !lead.orderPlan.fit) return "Согласовать бюджет или состав — обязательные работы дороже.";
      return "Проверить бюджет и подготовить смету для клиента.";
    }
    if (lead.order.offer.revision !== lead.order.confirmations.at(-1)?.revision) return "Получить подтверждение клиента по ссылке.";
    return "Сверить задание бригаде и проверить время выезда в панели заказа.";
  }
  if (lead.service.policy === "diagnosis") return "Подтвердить приём устройства и предложить диагностику.";
  if (!lead.summary.quote) return "Проверить актуальную ставку и согласовать условия с клиентом.";
  return "Проверить свободное время, подтвердить ориентир и согласовать визит.";
}

function requestSummary(lead: Lead) {
  const parts = lead.service.fields.map((field) => {
    const value = lead.fields[field.key]?.value;
    return value ? display(field, value) : "";
  }).filter(Boolean);
  return parts.length ? parts.join(" · ") : lead.service.name;
}

export function Login({ onLogin }: { onLogin: () => void }) {
  const [password, setPassword] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setBusy(true);
    setError("");
    try {
      await api("/session", "POST", { password });
      onLogin();
    } catch (reason) {
      setError(message(reason));
    } finally {
      setBusy(false);
    }
  }
  return <section className="panel pad login">
    <h1>Кабинет менеджера</h1>
    <p className="muted">Введите пароль, чтобы открыть заявки и настройки услуг.</p>
    <Alert text={error} />
    <form onSubmit={submit}>
      <label className="label"><span>Пароль</span>
        <input type="password" autoComplete="current-password" required value={password}
          onChange={(event) => setPassword(event.target.value)} />
      </label>
      <div className="controls"><Button kind="primary" type="submit" disabled={busy}>{busy ? "Входим…" : "Войти"}</Button></div>
    </form>
  </section>;
}

export function Manager({ onLogout }: { onLogout: () => void }) {
  const [leads, setLeads] = useState<Lead[]>();
  const [error, setError] = useState("");
  const [selected, setSelected] = useState(linkedLead);
  const [filter, setFilter] = useState<Filter>("all");
  const [query, setQuery] = useState("");
  const [revision, setRevision] = useState(0);
  const [paused, setPaused] = useState(false);
  const [audit, setAudit] = useState<AuditRow[]>();
  const [auditing, setAuditing] = useState(false);
  const [older, setOlder] = useState<Lead>();
  const detail = useRef<HTMLElement>(null);
  const queue = useRef<HTMLDivElement>(null);
  const previousQueue = useRef<Map<string, number>>(null);

  function rememberQueue() {
    const list = queue.current;
    if (!list || !motionAllowed()) return;
    const origin = list.getBoundingClientRect().top - list.scrollTop;
    previousQueue.current = new Map(Array.from(list.querySelectorAll<HTMLButtonElement>("[data-lead-id]"), (row) =>
      [row.dataset.leadId!, row.getBoundingClientRect().top - origin]));
  }

  useLayoutEffect(() => {
    const previous = previousQueue.current;
    previousQueue.current = null;
    const list = queue.current;
    if (!previous || !list || !motionAllowed()) return;
    const bottom = list.scrollTop + list.clientHeight;
    const visible = Array.from(list.querySelectorAll<HTMLButtonElement>("[data-lead-id]"))
      .filter((row) => row.offsetTop < bottom && row.offsetTop + row.offsetHeight > list.scrollTop);
    const effects: Animation[] = [];
    for (const [index, row] of visible.entries()) {
      const before = previous.get(row.dataset.leadId!);
      if (before === undefined) {
        effects.push(row.animate([{ opacity: .48, translate: "0 6px" }, { opacity: 1, translate: "0 0" }],
          { duration: 205, delay: Math.min(index, 4) * 25, easing: settle, fill: "backwards" }));
      } else {
        const distance = Math.max(-48, Math.min(48, before - row.offsetTop));
        if (Math.abs(distance) > 1) {
          effects.push(row.animate([{ translate: `0 ${distance}px` }, { translate: "0 0" }], { duration: 230, easing: settle }));
        }
      }
    }
    return () => { effects.forEach((effect) => effect.cancel()); };
  }, [filter, query, leads, older]);

  useEffect(() => {
    if (!linkedLead) return;
    let active = true;
    api<Lead>(`/manager/leads/${encodeURIComponent(linkedLead)}`).then((lead) => {
      if (active) setOlder(lead);
    }).catch((failure) => {
      if (active && failure instanceof ApiError && failure.status === 401) onLogout();
    });
    return () => { active = false; };
  }, [onLogout]);

  useEffect(() => {
    if (paused) return;
    let active = true;
    async function refresh() {
      try {
        const response = await api<Lead[]>("/manager/leads");
        if (active) {
          setLeads(response);
          setError("");
        }
      } catch (reason) {
        if (!active) return;
        if (reason instanceof ApiError && reason.status === 401) onLogout();
        else setError(message(reason));
      }
    }
    void refresh();
    const timer = window.setInterval(() => { if (!document.hidden) void refresh(); }, 5000);
    return () => { active = false; window.clearInterval(timer); };
  }, [onLogout, paused, revision]);

  const all = leads ?? [];
  const visible = older && !all.some((item) => item.id === older.id) ? [...all, older] : all;
  const needle = query.trim().toLowerCase();
  const shown = visible.filter((lead) =>
    matchesFilter(lead, filter) &&
    [String(lead.number), lead.service.name, lead.customer, lead.text].some((value) => value.toLowerCase().includes(needle)),
  );
  const current = shown.find((lead) => lead.id === selected) ?? shown[0];
  const readyAtIntake = all.filter((lead) => lead.readyAtIntake).length;
  const clarifications = all.reduce((sum, lead) => sum + lead.clarifications, 0);
  const autoConfirmed = all.filter((lead) => lead.autoConfirmed).length;

  function choose(id: string) {
    setSelected(id);
    setPaused(false);
    if (window.matchMedia("(max-width: 760px)").matches) {
      detail.current?.scrollIntoView({ block: "start", behavior: motionAllowed() ? "smooth" : "instant" });
    }
  }

  async function checkOrders() {
    setAuditing(true);
    setError("");
    try {
      setAudit(await api<AuditRow[]>("/manager/order-audit"));
    } catch (reason) {
      if (reason instanceof ApiError && reason.status === 401) onLogout();
      else setError(message(reason));
    } finally { setAuditing(false); }
  }

  async function chooseAudit(id: string) {
    if (!visible.some((lead) => lead.id === id)) {
      try { setOlder(await api<Lead>(`/manager/leads/${id}`)); }
      catch (reason) { setError(message(reason)); return; }
    }
    setFilter("all");
    setQuery("");
    choose(id);
  }

  const readyPercent = all.length ? Math.round(100 * readyAtIntake / all.length) : 0;

  return <div className="journal">
    <header className="page-head journal-head">
      <div><p className="context">Кабинет менеджера</p><h1>Очередь заявок</h1></div>
      <div className="controls">
        <Button onClick={() => setRevision((value) => value + 1)} disabled={paused}>Обновить</Button>
        <Button onClick={() => void checkOrders()} disabled={auditing}>
          {auditing ? <span className="motion-pending">Проверяем…</span> : "Проверить заказы перед выездом"}
        </Button>
        <a className="button primary" href="/request/cleaning">Открыть диалог клиента</a>
      </div>
    </header>
    <Alert text={error} />
    {audit && <AuditReport rows={audit} onChoose={(id) => void chooseAudit(id)} />}
    <div className="manager-grid">
      <section className="panel queue" aria-label="Список заявок">
        <div className="queue-head">
          <div className="queue-title"><h2>Входящие</h2><span aria-label="Заявок в списке">{shown.length}</span></div>
          <label className="label"><span className="visually-hidden">Поиск по заявкам</span><input
            type="search" placeholder="Поиск по заявкам" value={query} onChange={(event) => {
              rememberQueue();
              setQuery(event.target.value); setPaused(false);
            }} /></label>
          <div className="filters" aria-label="Статус заявки">{(Object.keys(filters) as Filter[]).map((key) =>
            <button type="button" className={key === filter ? "choice active" : "choice"} key={key}
              aria-pressed={key === filter} onClick={() => {
                if (key !== filter) rememberQueue();
                setFilter(key);
                setPaused(false);
              }}>{filters[key]}</button>)}
          </div>
        </div>
        <div className="queue-list" ref={queue}>
          {shown.map((lead) => <button className={`queue-row ${lead.id === current?.id ? "selected" : ""}`} type="button"
            key={lead.id} data-lead-id={lead.id} aria-pressed={lead.id === current?.id} onClick={() => choose(lead.id)}>
            <span className={`queue-mark ${lead.orderCheck?.status === "mismatch" ? "review" : leadState(lead)}`} aria-hidden="true">
              {lead.customer.trim().slice(0, 1).toUpperCase()}
            </span>
            <span className="queue-row-body">
              <strong>{lead.customer}</strong>
              <span>{lead.service.name}</span>
              <small>{leadNumber(lead.number)} · {timestamp(lead.created)}</small>
            </span>
            <QueueStatus lead={lead} />
          </button>)}
          {shown.length === 0 && <p className="empty motion-result">{!leads ? (error || "Загружаем заявки…") : all.length ? "Заявок по этому фильтру нет." : "Новые заявки появятся здесь."}</p>}
        </div>
      </section>
      <section ref={detail} className="lead-stage" aria-label="Выжимка заявки">
        {current ? <LeadDetail key={current.id} lead={current} onEdit={setPaused}
          onLogout={onLogout} onReload={() => { setPaused(false); setRevision((value) => value + 1); }}
          onUpdate={(result) => {
            setLeads((items) => items?.map((item) => item.id === result.id ? result : item));
            setOlder((item) => item?.id === result.id ? result : item);
            if (audit && result.orderCheck) {
              setAudit((rows) => rows?.flatMap((row) => {
                if (row.id !== result.id) return [row];
                return result.status === "closed" ? [] : [{ ...row, audit: result.orderCheck! }];
              }));
            }
          }} />
          : <p className="panel empty">Выжимка откроется здесь. <a href="/">Открыть форму клиента</a></p>}
      </section>
    </div>
    {leads && <details className="journal-summary">
      <summary>Сводка журнала</summary>
      <div className="stats">
        <p className="stat"><span>Заявок в журнале</span><strong>{all.length}</strong></p>
        <p className="stat"><span>Сметы без менеджера</span>
          <strong>{all.length ? Math.round(100 * autoConfirmed / all.length) + "%" : "—"}</strong>
          <span>{autoConfirmed} из {all.length} заявок</span>
        </p>
        <div className="stat">
          <p><span>Готовы при получении</span><strong>{all.length ? readyPercent + "%" : "—"}</strong></p>
          <div aria-hidden="true" className="readiness-meter"><i style={{ width: readyPercent + "%" }} /></div>
        </div>
        <p className="stat"><span>Уточнений на заявку</span>
          <strong>{all.length ? (clarifications / all.length).toLocaleString("ru-RU", { maximumFractionDigits: 2 }) : "—"}</strong>
        </p>
      </div>
    </details>}
  </div>;
}

function LeadDetail({ lead, onUpdate, onEdit, onLogout, onReload }: {
  lead: Lead; onUpdate: (lead: Lead) => void; onEdit: (editing: boolean) => void; onLogout: () => void; onReload: () => void;
}) {
  const [editing, setEditing] = useState(false);
  const [values, setValues] = useState<Record<string, string>>({});
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [clipboard, setClipboard] = useState("");
  const [deskTab, setDeskTab] = useState<DeskTab>("actions");
  const orderActions = useRef<OrderWorkspaceActions>(null);
  const deskBody = useRef<HTMLDivElement>(null);
  const previousDeskHeight = useRef<number>(null);

  useLayoutEffect(() => {
    const body = deskBody.current;
    const from = previousDeskHeight.current;
    previousDeskHeight.current = null;
    if (!body || from === null || !motionAllowed()) return;
    const to = body.offsetHeight;
    if (Math.abs(from - to) < 2) return;
    const effect = body.animate([
      { height: `${from}px`, overflow: "clip" },
      { height: `${to}px`, overflow: "clip" },
    ], { duration: 255, easing: settle });
    return () => effect.cancel();
  }, [deskTab]);

  function chooseDeskTab(tab: DeskTab) {
    if (tab === deskTab) return;
    if (motionAllowed() && deskBody.current) previousDeskHeight.current = deskBody.current.getBoundingClientRect().height;
    if (editing) changeEditing(false);
    setDeskTab(tab);
  }

  function changeEditing(active: boolean) {
    if (active) setValues(Object.fromEntries(lead.service.fields.map((field) => [field.key, lead.fields[field.key]?.value ?? ""])));
    setEditing(active);
    onEdit(active);
  }

  async function apply(action: LeadAction) {
    if (busy) return;
    setBusy(true);
    onEdit(true);
    setError("");
    setNotice("");
    try {
      const updated = await api<Lead>(`/manager/leads/${lead.id}`, "PATCH", {
        action, version: lead.version, values: action === "edit" ? values : undefined,
      });
      setEditing(false);
      onUpdate(updated);
      setNotice(eventLabels[action] + ".");
      onEdit(false);
    } catch (reason) {
      setError(message(reason));
      if (reason instanceof ApiError) {
        if (reason.status === 401) onLogout();
        if (reason.status === 409) {
          setEditing(false);
          onReload();
          return;
        }
      }
      onEdit(editing);
    } finally {
      setBusy(false);
    }
  }

  async function copy(questions: boolean) {
    const approved = lead.order?.confirmations.at(-1);
    const price = approved ? "Подтверждённая смета " + money(approved.estimate.total)
      : lead.summary.quote && !lead.oven && !lead.extras?.length ? "Предварительно " + money(lead.summary.quote.total) : "Цена требует подтверждения.";
    const text = questions
      ? [`Здравствуйте! Пишу по заявке ${leadNumber(lead.number)}. Подскажите, пожалуйста:`,
        ...missingLabels(lead).map((label) => "• " + label)].join("\n")
      : [`Заявка ${leadNumber(lead.number)} · ${lead.customer} · ${lead.contact}`,
        requestSummary(lead), price,
        nextStep(lead)].join("\n");
    await copyText(text, questions ? "Вопросы скопированы." : "Выжимка скопирована.");
  }

  async function copyText(text: string, feedback: string) {
    setNotice("");
    setClipboard("");
    try {
      await navigator.clipboard.writeText(text);
      setNotice(feedback);
    } catch {
      setClipboard(text);
    }
  }

  async function syncFromDesk() {
    setBusy(true);
    setError("");
    setNotice("");
    try {
      await orderActions.current?.syncAssignment();
    } finally { setBusy(false); }
  }

  const approved = lead.order?.confirmations.at(-1);
  const audit = lead.orderCheck;
  const estimate = approved?.estimate ?? lead.order?.offer?.estimate;
  const offer = lead.order?.offer;
  const assignment = lead.order?.assignment;
  const pending = offer && offer.revision !== approved?.revision;
  const canTake = lead.summary.ready && lead.status !== "accepted" && lead.status !== "closed";

  let actionTitle = "Что делать сейчас";
  let actionText = nextStep(lead);
  let primary: { label: string; run: () => void } | undefined;

  if (lead.status === "closed") {
    primary = { label: "Вернуть в очередь", run: () => void apply("reopen") };
  } else if (approved && assignment && audit?.assignmentMismatch) {
    actionTitle = "Расхождение перед выездом";
    actionText = `Клиент согласовал мойку окон · ${approved.estimate.windows} шт. за ${money(approved.estimate.total)}. В задании · ${assignment.windows} шт. за ${money(assignment.total)}.`;
    primary = { label: "Обновить задание по смете", run: () => void syncFromDesk() };
  } else if (approved && assignment?.invoice != null && audit?.invoiceDelta) {
    actionTitle = "Счёт отличается от сметы";
    actionText = `В счёте ${money(assignment.invoice)}, клиент подтвердил ${money(approved.estimate.total)}. Сверьте счёт и внесите фактическую сумму.`;
    primary = { label: "Сверить сумму счёта", run: () => orderActions.current?.editInvoice() };
  } else if (!lead.summary.ready) {
    actionTitle = "Нужно уточнить заявку";
    primary = lead.status === "waiting"
      ? { label: "Внести ответ клиента", run: () => changeEditing(true) }
      : { label: "Скопировать вопросы", run: () => void copy(true) };
  } else if (pending) {
    actionTitle = "Ожидаем подтверждения";
    actionText = offer.automatic ? "Клиент уже получил смету и может подтвердить её сам."
      : "Отправьте клиенту ссылку, чтобы он подтвердил состав работ и цену.";
    if (!offer.automatic) primary = { label: "Скопировать ссылку на смету", run: () => {
      const url = new URL("/estimate/" + offer.token, location.origin);
      void copyText(url.href, "Ссылка на смету скопирована.");
    } };
  } else if (approved) {
    actionTitle = "Смета согласована";
    actionText = lead.autoConfirmed ? "Клиент подтвердил цену самостоятельно." : "Клиент подтвердил состав и стоимость.";
  } else if (needsManager(lead) && lead.managerReason) {
    actionTitle = "Нужно решение менеджера";
    const plan = lead.orderPlan;
    const intent = lead.order?.intent;
    actionText = plan?.full && plan.overBy && !plan.fit && intent
      ? `Полный состав стоит ${money(plan.full.total)} при бюджете ${money(intent.budget)}. Согласуйте цену или объём.`
      : lead.managerReason;
    if (lead.service.id === "cleaning" && lead.summary.quote
      && ((!lead.oven && !lead.extras?.length) || lead.order?.extras?.length || lead.order?.oven)) {
      primary = { label: "Открыть расчёт", run: () => orderActions.current?.prepareEstimate() };
    }
  } else if (lead.service.id === "cleaning" && !offer && lead.summary.quote) {
    actionText = "Составьте предложение по запросу клиента. Затем сможете отправить ссылку для подтверждения.";
    primary = { label: "Подготовить смету", run: () => orderActions.current?.prepareEstimate() };
  } else if (canTake) {
    primary = { label: "Взять в работу", run: () => void apply("accept") };
  }

  return <article className="lead-layout">
    <div className="lead-document panel pad">
      <div className="detail-head"><div className="detail-title">
        <p className="context">{leadNumber(lead.number)} · {lead.customer}</p>
        <h2>{lead.service.name}</h2>
      </div><Status lead={lead} /></div>
      <p className="lead-meta">{timestamp(lead.created)} <span aria-hidden="true">·</span> {modeLabels[lead.mode]}</p>
      <a className="mobile-desk-link" href="#lead-desk">К действиям по заявке</a>
      <div className="lead-request" id="lead-source">
        <h3>Запрос клиента</h3>
        <p>{lead.text || "Клиент заполнил поля вручную."}</p>
      </div>
      <div className="lead-facts">
        <h3>Данные заявки</h3>
        <table className="facts"><tbody>
          <tr><th scope="row">Контакт</th><td>{lead.contact}</td></tr>
          {lead.service.fields.map((field) => {
            const entry = lead.fields[field.key];
            return (entry?.value || field.required) && <tr key={field.key}>
              <th scope="row">{field.label}</th>
              <td>{entry?.value ? display(field, entry.value) : <span className="status wait">Нужно уточнить</span>}
                {entry?.value && <small>{origin(entry)}</small>}
              </td>
            </tr>;
          })}
          {!lead.extras?.length && lead.oven && <tr><th scope="row">Мытьё духовки изнутри</th><td>
            {lead.oven.kind === "household" ? "Бытовая" : lead.oven.kind === "industrial" ? "Промышленная" : "Тип не указан"}
            {lead.oven.count ? ` · ${lead.oven.count} шт.` : " · Количество не указано"}
            <small>Из запроса «{lead.oven.evidence}»</small>
          </td></tr>}
          {lead.extras?.map((extra) => <tr key={extra.code}><th scope="row">{extra.label}</th><td>
            {extra.variant === "household" ? "Бытовая" : extra.variant === "industrial" ? "Промышленная" : extra.variant || "Вариант не указан"}
            {extra.count ? ` · ${extra.count}` : " · Количество не указано"}
            <small>Из запроса «{extra.evidence}»</small>
          </td></tr>)}
        </tbody></table>
      </div>
      {!lead.order && !lead.oven && !lead.extras?.length && <Price service={lead.service} quote={lead.summary.quote} />}
      <details className="source" id="lead-history"><summary>История заявки</summary>
        <ol className="history">{lead.events.map((event, index) =>
          <li key={index}><span>{eventLabels[event.action]}</span><time dateTime={event.at}>{timestamp(event.at)}</time></li>)}</ol>
      </details>
      {lead.service.id === "cleaning" && <OrderWorkspace lead={lead} onUpdate={onUpdate} onLogout={onLogout} onReload={onReload}
        ref={orderActions} onDeskFeedback={(failure, feedback) => { setError(failure); setNotice(feedback); }} />}
    </div>
    <aside className="lead-desk" id="lead-desk" aria-label="Панель заказа">
      <header className="desk-head"><h2>Панель заказа</h2><span>{leadNumber(lead.number)}</span></header>
      <div className="desk-tabs" data-current={deskTab} aria-label="Раздел панели заказа">
        {(Object.keys(deskTabs) as DeskTab[]).map((key) => <button type="button" key={key}
          aria-pressed={deskTab === key} onClick={() => chooseDeskTab(key)}>
          {deskTabs[key]}
        </button>)}
      </div>
      <Alert text={error} />
      <div className="desk-tab-body" ref={deskBody}>
        <div className="desk-tab-pane" key={deskTab}>
          {deskTab === "actions" && <>
            <div className={`desk-card ${audit?.status === "mismatch" || !lead.summary.ready ? "needs-review" : "is-action"}`}>
              <h3>{actionTitle}</h3>
              <p>{actionText}</p>
              {approved && <ManagerVisit id={lead.id} />}
              {audit?.status === "mismatch" && <p className="desk-delta">
                {audit.windowDelta !== 0 && <span>{audit.windowDelta > 0 ? "+" : ""}{audit.windowDelta} окна</span>}
                {audit.totalDelta !== 0 && <span>{audit.totalDelta > 0 ? "+" : ""}{money(audit.totalDelta)} по заданию</span>}
                {audit.invoiceDelta != null && audit.invoiceDelta !== 0 && <span>{audit.invoiceDelta > 0 ? "+" : ""}{money(audit.invoiceDelta)} по счёту</span>}
              </p>}
              {!editing && primary && <div className="desk-next">
                <Button kind="primary" disabled={busy} onClick={primary.run}>{primary.label}</Button>
              </div>}
              {audit?.status === "mismatch" && <a className="desk-link" href="#dispatch">К заданию бригады</a>}
            </div>
            {lead.service.id === "cleaning" && <div className="desk-card is-estimate">
              <div className="desk-card-head">
                <h3>{approved ? "Подтверждённая смета" : estimate ? "Смета на согласовании" : "Смета и сверка"}</h3>
                {estimate && <strong>{money(estimate.total)}</strong>}
              </div>
              {estimate ? <p>{estimate.area} м² · окон {estimate.windows}{approved ? ` · версия ${approved.revision}` : ""}</p>
                : <p>{lead.orderPlan?.overBy && !lead.orderPlan.fit
                  ? `Обязательный состав дороже бюджета на ${money(lead.orderPlan.overBy)}.`
                  : "Состав работ, версия сметы и задание бригаде."}</p>}
              <a className="desk-link" href="#order-workspace">Перейти к смете и сверке</a>
            </div>}
            {editing ? <form className="manager-reveal" onSubmit={(event) => { event.preventDefault(); void apply("edit"); }}>
              <h3>Уточнить данные</h3>
              <div className="input-grid">
                {lead.service.fields.map((field) => <FieldInput key={field.key} field={field} date={lead.date}
                  value={values[field.key] ?? ""} detail={origin(lead.fields[field.key])}
                  onChange={(value) => setValues({ ...values, [field.key]: value })} />)}
              </div>
              <div className="controls"><Button type="submit" kind="primary" disabled={busy}>Сохранить</Button>
                <Button onClick={() => changeEditing(false)} disabled={busy}>Отмена</Button></div>
            </form> : <div className="controls desk-controls">
              {lead.status !== "closed" && <>
                {canTake && primary?.label !== "Взять в работу" &&
                  <Button disabled={busy} onClick={() => void apply("accept")}>Взять в работу</Button>}
                {!lead.summary.ready && lead.status === "new" &&
                  <Button disabled={busy} onClick={() => void apply("clarify")}>Отметить запрос уточнений</Button>}
                {primary?.label !== "Внести ответ клиента" &&
                  <Button disabled={busy} onClick={() => changeEditing(true)}>Уточнить данные</Button>}
                <Button kind="text" disabled={busy} onClick={() => void apply("close")}>Закрыть заявку</Button>
              </>}
              <Button kind="text" onClick={() => void copy(false)}>Скопировать выжимку</Button>
            </div>}
          </>}
          {deskTab === "estimate" && <div className="desk-card is-estimate">
            <h3>{approved ? "Подтверждённая смета" : estimate ? "Смета на согласовании" : "Текущая оценка"}</h3>
            {estimate
              ? <><p className="desk-value">{money(estimate.total)}</p><p>{estimate.area} м² · окон {estimate.windows}</p></>
              : <p>{lead.summary.quote ? money(lead.summary.quote.total) : "Цена пока не рассчитана."}</p>}
            {lead.service.id === "cleaning" && <a className="desk-link" href="#order-workspace">Открыть состав и версии</a>}
          </div>}
          {deskTab === "sources" && <div className="desk-card is-source">
            <h3>Источники заявки</h3>
            <p>{modeLabels[lead.mode]}</p>
            <a className="desk-link" href="#lead-source">Читать запрос клиента</a>
            <a className="desk-link" href="#lead-history">Перейти к истории</a>
          </div>}
        </div>
      </div>
      {clipboard && <label className="label copy-box"><span>Текст для копирования</span>
        <textarea readOnly value={clipboard} onFocus={(event) => event.target.select()} /></label>}
      {notice && <p className="notice positive manager-reveal" role="status">{notice}</p>}
    </aside>
  </article>;
}
