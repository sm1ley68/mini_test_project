import { useEffect, useLayoutEffect, useRef, useState, type FormEvent } from "react";
import { api, ApiError, display, leadNumber, message, money, timestamp, type Lead, type LeadAction, type AuditRow, type Reminder } from "./api";
import { Alert, Button, FieldInput, Price, origin } from "./components";
import { AuditReport, OrderWorkspace, type OrderWorkspaceActions } from "./OrderWorkspace";
import { visitDates, VisitPicker } from "./VisitBooking";
import { motionAllowed, settle, SmoothRegion, UpdateIndicator } from "./motion";

type Filter = "all" | "ready" | "review" | "waiting" | "approved" | "booked" | "accepted" | "closed";
const filters: Record<Filter, string> = {
  all: "Все", review: "Нужно решение", waiting: "Ждут клиента", approved: "Ждут записи", booked: "Выезд назначен",
  ready: "Готовы", accepted: "В работе", closed: "Закрыты",
};
const eventLabels: Record<Lead["events"][number]["action"], string> = {
  submitted: "Заявка получена", edit: "Параметры уточнены", accept: "Взята в работу",
  clarify: "Запрошено уточнение", close: "Закрыта", reopen: "Возвращена в очередь",
  publish_estimate: "Создана ссылка на смету", auto_estimate: "Сервис подготовил смету автоматически", estimate_confirmed: "Клиент подтвердил смету",
  record_assignment: "Записано переданное задание", sync_assignment: "Задание обновлено по смете",
  book_repeat: "Зафиксирован повторный визит",
};
const deskTabs = { actions: "Действия", estimate: "Смета", sources: "Источники" };
const leadFromURL = () => new URLSearchParams(location.search).get("lead") ?? "";
const narrowQueue = () => window.matchMedia("(max-width: 760px)").matches;
type DeskTab = keyof typeof deskTabs;
const modeLabels = {
  polza: "Разбор через Polza.ai", rules: "Локальный разбор", manual: "Ручной ввод", fallback: "Локальный разбор при сбое ИИ",
};

const workflow = {
  budget: { label: "Нужно согласовать бюджет", tone: "wait", filter: "review" },
  assignment: { label: "Расхождение в задании", tone: "wait", filter: "review" },
  invoice: { label: "Расхождение в счёте", tone: "wait", filter: "review" },
  approval: { label: "Ждёт подтверждения сметы", tone: "waiting", filter: "waiting" },
  approved: { label: "Смета согласована", tone: "good", filter: "approved" },
  awaitingVisit: { label: "Ждёт выбора времени", tone: "waiting", filter: "approved" },
  booked: { label: "Выезд назначен", tone: "good", filter: "booked" },
  visitAttention: { label: "Нужно подобрать время", tone: "wait", filter: "review" },
  answer: { label: "Ждёт ответа", tone: "waiting", filter: "waiting" },
  missing: { label: "Нужно уточнить данные", tone: "wait", filter: "review" },
  decision: { label: "Нужно решение", tone: "wait", filter: "review" },
  ready: { label: "Готова к работе", tone: "good", filter: "ready" },
  accepted: { label: "В работе", tone: "good", filter: "accepted" },
  closed: { label: "Закрыта", tone: "", filter: "closed" },
} as const satisfies Record<string, { label: string; tone: string; filter: Filter }>;

function workflowState(lead: Lead): keyof typeof workflow {
  if (lead.status === "closed") return "closed";
  if (lead.orderCheck?.assignmentMismatch) return "assignment";
  if (lead.orderCheck?.invoiceDelta) return "invoice";
  if (lead.visitState) {
    return { awaiting: "awaitingVisit", booked: "booked", attention: "visitAttention" }[lead.visitState.status] as keyof typeof workflow;
  }
  const revision = lead.order?.offer?.revision;
  if (revision !== undefined) return lead.order?.confirmations.at(-1)?.revision === revision ? "approved" : "approval";
  if (lead.orderPlan?.overBy && !lead.orderPlan.fit) return "budget";
  if (lead.status === "waiting") return "answer";
  if (!lead.summary.ready) return "missing";
  if (lead.status === "accepted") return "accepted";
  if (lead.managerReason) return "decision";
  return "ready";
}

function WorkflowBadge({ state }: { state: keyof typeof workflow }) {
  const { label, tone } = workflow[state];
  return <span className={`status workflow-status ${tone}`}>{label}</span>;
}

function missingLabels(lead: Lead) {
  return lead.service.fields.filter((field) => lead.summary.missing.includes(field.key)).map((field) => field.label);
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
  return <section className="panel pad login motion-result">
    {busy && <UpdateIndicator>Открываем кабинет…</UpdateIndicator>}
    <h1>Кабинет менеджера</h1>
    <p className="muted">Введите пароль, чтобы открыть заявки и настройки услуг.</p>
    <Alert text={error} />
    <form onSubmit={submit}>
      <label className="label"><span>Пароль</span>
        <input type="password" autoComplete="current-password" required value={password}
          onChange={(event) => setPassword(event.target.value)} />
      </label>
      <div className="controls"><Button kind="primary" type="submit" disabled={busy}>Войти</Button></div>
    </form>
  </section>;
}

export function Manager({ onLogout }: { onLogout: () => void }) {
  const [leads, setLeads] = useState<Lead[]>();
  const [reminders, setReminders] = useState<Reminder[]>([]);
  const [error, setError] = useState("");
  const [selected, setSelected] = useState(leadFromURL);
  const [opened, setOpened] = useState(leadFromURL);
  const [openError, setOpenError] = useState<{ id: string; message: string }>();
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
  const showingDetail = useRef(false);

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
        effects.push(row.animate([{ opacity: .86, translate: "0 3px" }, { opacity: 1, translate: "0 0" }],
          { duration: 185, delay: Math.min(index, 3) * 16, easing: settle, fill: "backwards" }));
      } else {
        const distance = Math.max(-22, Math.min(22, before - row.offsetTop));
        if (Math.abs(distance) > 1) {
          effects.push(row.animate([{ translate: `0 ${distance}px` }, { translate: "0 0" }], { duration: 230, easing: settle }));
        }
      }
    }
    return () => { effects.forEach((effect) => effect.cancel()); };
  }, [filter, query, leads, older]);

  const needsLinkedLead = !!opened && older?.id !== opened && !leads?.some((lead) => lead.id === opened);
  useEffect(() => {
    if (!needsLinkedLead) return;
    let active = true;
    api<Lead>(`/manager/leads/${encodeURIComponent(opened)}`).then((lead) => {
      if (active) setOlder(lead);
    }).catch((failure) => {
      if (!active) return;
      if (failure instanceof ApiError && failure.status === 401) onLogout();
      else setOpenError({ id: opened, message: message(failure) });
    });
    return () => { active = false; };
  }, [opened, needsLinkedLead, onLogout]);

  useEffect(() => {
    function restoreSelection() {
      const id = leadFromURL();
      setOpened(id);
      if (id) setSelected(id);
      setPaused(false);
    }
    window.addEventListener("popstate", restoreSelection);
    return () => window.removeEventListener("popstate", restoreSelection);
  }, []);

  useLayoutEffect(() => {
    if (narrowQueue()) {
      if (opened) {
        window.scrollTo({ top: 0, behavior: "instant" });
        detail.current?.focus({ preventScroll: true });
      } else if (showingDetail.current) {
        queue.current?.querySelector<HTMLButtonElement>(".selected")?.focus({ preventScroll: true });
      }
    }
    showingDetail.current = !!opened;
  }, [opened]);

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
    function refreshReminders() {
      void api<Reminder[]>("/manager/reminders").then((items) => { if (active) setReminders(items); }).catch(() => {});
    }
    refreshReminders();
    const timer = window.setInterval(() => {
      if (!document.hidden) { void refresh(); refreshReminders(); }
    }, 5000);
    return () => { active = false; window.clearInterval(timer); };
  }, [onLogout, paused, revision]);

  const all = leads ?? [];
  const visible = older && !all.some((item) => item.id === older.id) ? [...all, older] : all;
  const needle = query.trim().toLowerCase();
  const shown = visible.filter((lead) =>
    (filter === "all" || workflow[workflowState(lead)].filter === filter) &&
    [String(lead.number), lead.service.name, lead.customer, lead.text].some((value) => value.toLowerCase().includes(needle)),
  );
  const current = opened
    ? visible.find((lead) => lead.id === opened)
    : shown.find((lead) => lead.id === selected) ?? shown[0];
  useEffect(() => {
    if (current?.id !== leadFromURL() || location.hash !== "#deferred-work") return;
    document.getElementById("deferred-work")?.scrollIntoView({ block: "start" });
  }, [current?.id]);
  const readyAtIntake = all.filter((lead) => lead.readyAtIntake).length;
  const clarifications = all.reduce((sum, lead) => sum + lead.clarifications, 0);
  const autoConfirmed = all.filter((lead) => lead.autoConfirmed).length;

  function choose(id: string) {
    setSelected(id);
    setPaused(false);
    const mobile = narrowQueue();
    if ((!mobile && !opened) || opened === id) return;
    const url = new URL(location.href);
    url.searchParams.set("lead", id);
    url.hash = "";
    if (mobile && !opened) history.pushState({ fromQueue: true }, "", url);
    else history.replaceState(history.state, "", url);
    setOpenError(undefined);
    setOpened(id);
  }

  function backToQueue() {
    setPaused(false);
    if (history.state?.fromQueue) {
      history.back();
      return;
    }
    const url = new URL(location.href);
    url.searchParams.delete("lead");
    url.hash = "";
    history.replaceState(null, "", url);
    setOpened("");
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

  return <div className="journal" data-detail={!!opened}>
    <header className="page-head journal-head">
      <div><p className="context">Кабинет менеджера</p><h1>Очередь заявок</h1></div>
      <div className="controls">
        <Button onClick={() => setRevision((value) => value + 1)} disabled={paused}>Обновить</Button>
        <Button kind="primary" onClick={() => void checkOrders()} disabled={auditing}>
          Проверить заказы перед выездом
        </Button>
        <a className="button text" href="/request/cleaning">Диалог клиента</a>
      </div>
    </header>
    <Alert text={error} />
    <SmoothRegion className="journal-audit">
      {auditing && <UpdateIndicator>Сверяем заказы перед выездом…</UpdateIndicator>}
      {audit && <AuditReport rows={audit} onChoose={(id) => void chooseAudit(id)} />}
    </SmoothRegion>
    <details className="panel reminder-queue">
      <summary>Напоминания об отложенных работах <strong>{reminders.length}</strong></summary>
      {reminders.length ? <ul>
        {reminders.map((item) => <li key={item.id}>
          <a href={`/manager?lead=${encodeURIComponent(item.id)}#deferred-work`}>{leadNumber(item.number)} · {item.customer}</a>
          <time dateTime={item.date}>{item.date.split("-").reverse().join(".")}</time>
        </li>)}
      </ul> : <p className="muted">На сегодня и предыдущие дни задач нет.</p>}
    </details>
    <div className="manager-grid">
      <section className="panel queue" aria-label="Список заявок">
        <div className="queue-head">
          <div className="queue-title"><h2>Входящие</h2><span aria-label="Заявок в списке">{shown.length}</span></div>
          <label className="label"><span className="visually-hidden">Поиск по заявкам</span><input
            type="search" placeholder="Поиск по заявкам" value={query} onChange={(event) => {
              rememberQueue();
              if (opened) backToQueue();
              setQuery(event.target.value); setPaused(false);
            }} /></label>
          <div className="filters" aria-label="Статус заявки">{(Object.keys(filters) as Filter[]).map((key) =>
            <button type="button" className={key === filter ? "choice active" : "choice"} key={key}
              aria-pressed={key === filter} onClick={() => {
                if (key !== filter) rememberQueue();
                if (opened) backToQueue();
                setFilter(key);
                setPaused(false);
              }}>{filters[key]}</button>)}
          </div>
        </div>
        <div className="queue-list" ref={queue}>
          {shown.map((lead) => {
            const state = workflowState(lead);
            return <button className={`queue-row ${lead.id === current?.id ? "selected" : ""}`} type="button"
              key={lead.id} data-lead-id={lead.id} aria-pressed={lead.id === current?.id} onClick={() => choose(lead.id)}>
              <span className={`queue-mark ${workflow[state].tone}`} aria-hidden="true">
                {lead.customer.trim().slice(0, 1).toUpperCase()}
              </span>
              <span className="queue-row-body">
                <strong>{lead.customer}</strong>
                <span>{lead.service.name}</span>
                <small>{leadNumber(lead.number)} · {timestamp(lead.created)}</small>
              </span>
              <WorkflowBadge state={state} />
            </button>;
          })}
          {shown.length === 0 && <p className="empty motion-result">{!leads ? (error || "Загружаем заявки…") : all.length ? "Заявок по этому фильтру нет." : "Новые заявки появятся здесь."}</p>}
        </div>
      </section>
      <section ref={detail} className="lead-stage" aria-label="Выжимка заявки" tabIndex={-1}>
        {opened && <div className="mobile-order-top">
          <Button kind="text" onClick={backToQueue}>← К очереди</Button>
          {current && <header>
            <p className="context">{leadNumber(current.number)} · {current.service.name}</p>
            <h1>{current.customer}</h1>
          </header>}
        </div>}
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
          : opened
            ? <p className="panel empty" role="status">{openError?.id === opened ? openError.message : "Загружаем заявку…"}</p>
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
  const [showVisit, setShowVisit] = useState(false);
  const orderActions = useRef<OrderWorkspaceActions>(null);
  function chooseDeskTab(tab: DeskTab) {
    if (tab === deskTab) return;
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
        actionText].filter(Boolean).join("\n");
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
  const offer = lead.order?.offer;
  const shownApproval = approved?.revision === offer?.revision ? approved : undefined;
  const estimate = offer?.estimate ?? approved?.estimate;
  const assignment = lead.order?.assignment;
  const canTake = lead.summary.ready && lead.status !== "accepted" && lead.status !== "closed";
  const state = workflowState(lead);
  const plan = lead.orderPlan;
  const intent = lead.order?.intent;

  let actionTitle = "Следующий шаг";
  let actionText = "";
  let primary: { label: string; run: () => void } | undefined;

  if (state === "closed") {
    actionText = "При необходимости верните заявку в очередь.";
    primary = { label: "Вернуть в очередь", run: () => void apply("reopen") };
  } else if (state === "assignment" && approved && assignment) {
    actionTitle = "Сверьте состав перед выездом";
    actionText = audit?.windowDelta
      ? `Окон в смете — ${approved.estimate.windows}, в задании — ${assignment.windows}. Сумма сметы ${money(approved.estimate.total)}, в задании ${money(assignment.total)}.`
      : audit?.notes.join(" ") || "Задание отличается от согласованной сметы.";
    primary = { label: "Обновить задание по смете", run: () => void syncFromDesk() };
  } else if (state === "invoice" && approved && assignment?.invoice != null) {
    actionTitle = "Проверьте выставленный счёт";
    actionText = `В счёте ${money(assignment.invoice)}, клиент подтвердил ${money(approved.estimate.total)}. Сверьте счёт и внесите фактическую сумму.`;
    primary = { label: "Сверить сумму счёта", run: () => orderActions.current?.editInvoice() };
  } else if (state === "budget" && plan?.full && intent) {
    actionTitle = "Согласуйте цену или объём работ";
    actionText = "Обязательные работы дороже бюджета. Подготовьте новый вариант после разговора с клиентом.";
    primary = { label: "Открыть расчёт", run: () => orderActions.current?.prepareEstimate() };
  } else if (state === "missing" || state === "answer") {
    actionTitle = state === "answer" ? "Внесите данные после ответа клиента" : "Уточните данные у клиента";
    actionText = missingLabels(lead).join(", ") || lead.managerReason || "Проверьте данные заявки.";
    primary = state === "answer"
      ? { label: "Внести ответ клиента", run: () => changeEditing(true) }
      : { label: "Скопировать вопросы", run: () => void copy(true) };
  } else if (state === "approval" && offer) {
    actionTitle = offer.automatic ? "Дождитесь ответа клиента" : "Отправьте клиенту смету";
    actionText = offer.automatic ? "Клиент уже получил смету и может подтвердить её сам."
      : "Отправьте клиенту ссылку, чтобы он подтвердил состав работ и цену.";
    if (!offer.automatic) primary = { label: "Скопировать ссылку на смету", run: () => {
      const url = new URL("/estimate/" + offer.token, location.origin);
      void copyText(url.href, "Ссылка на смету скопирована.");
    } };
  } else if (state === "approved" || state === "awaitingVisit" || state === "booked" || state === "visitAttention") {
    actionTitle = state === "booked" ? "Время выезда согласовано" : "Согласуйте время выезда";
    actionText = lead.autoConfirmed ? "Клиент подтвердил цену самостоятельно." : "Клиент подтвердил состав и стоимость.";
    if (lead.visitState?.reason) actionText = lead.visitState.reason;
    primary = { label: showVisit ? "Свернуть запись" : lead.visitState?.booking ? "Управлять записью" : "Подобрать время", run: () => setShowVisit(!showVisit) };
  } else if (state === "decision" && lead.service.policy !== "diagnosis") {
    actionTitle = "Подготовьте предложение для клиента";
    actionText = lead.managerReason ?? "";
    if (lead.service.id === "cleaning" && lead.summary.quote
      && ((!lead.oven && !lead.extras?.length) || lead.order?.extras?.length || lead.order?.oven)) {
      primary = { label: "Открыть расчёт", run: () => orderActions.current?.prepareEstimate() };
    } else {
      primary = { label: "Скопировать данные для оценки", run: () => void copy(false) };
    }
  } else if (lead.service.id === "cleaning" && !offer && lead.summary.quote) {
    actionText = "Составьте предложение по запросу клиента. Затем сможете отправить ссылку для подтверждения.";
    primary = { label: "Подготовить смету", run: () => orderActions.current?.prepareEstimate() };
  } else if (canTake) {
    actionText = lead.service.policy === "diagnosis" ? "Свяжитесь с клиентом и согласуйте диагностику." : "Проверьте данные и примите заявку.";
    primary = { label: "Взять в работу", run: () => void apply("accept") };
  } else {
    actionText = lead.service.policy === "diagnosis" ? "Согласуйте с клиентом диагностику и её условия." : "Согласуйте с клиентом дальнейшие действия.";
  }

  return <article className="lead-layout">
    <aside className="lead-desk" id="lead-desk" aria-label="Панель заказа">
      <header className="desk-head"><h2>Панель заказа</h2><WorkflowBadge state={state} /></header>
      <div className="desk-tabs" data-current={deskTab} aria-label="Раздел панели заказа">
        {(Object.keys(deskTabs) as DeskTab[]).map((key) => <button type="button" key={key}
          aria-pressed={deskTab === key} onClick={() => chooseDeskTab(key)}>
          {deskTabs[key]}
        </button>)}
      </div>
      <Alert text={error} />
      <SmoothRegion className="desk-tab-body">
        <div className="desk-tab-pane" key={deskTab}>
          {deskTab === "actions" && <>
            <div className={`desk-card ${workflow[state].tone === "wait" ? "needs-review" : "is-action"}`}>
              <h3>{actionTitle}</h3>
              <p>{actionText}</p>
              {state === "budget" && plan?.full && intent && <dl className="budget-gap">
                <div><dt>Бюджет</dt><dd>{money(intent.budget)}</dd></div>
                <div><dt>Полный заказ</dt><dd>{money(plan.full.total)}</dd></div>
                <div><dt>Сверх бюджета</dt><dd>+{money(plan.overBy)}</dd></div>
              </dl>}
              {lead.visitState?.booking && <p className="desk-booking">
                <strong>{lead.visitState.status === "attention" ? "Предыдущее время" : "Выезд забронирован"}</strong><br />
                {visitDates(lead.visitState.booking, lead.visitState.timeZone)} · {lead.visitState.booking.slot.crew}
              </p>}
              {audit?.status === "mismatch" && <p className="desk-delta">
                {audit.windowDelta !== 0 && <span>{audit.windowDelta > 0 ? "+" : ""}{audit.windowDelta} окна</span>}
                {audit.totalDelta !== 0 && <span>{audit.totalDelta > 0 ? "+" : ""}{money(audit.totalDelta)} по заданию</span>}
                {audit.invoiceDelta != null && audit.invoiceDelta !== 0 && <span>{audit.invoiceDelta > 0 ? "+" : ""}{money(audit.invoiceDelta)} по счёту</span>}
              </p>}
              {!editing && primary && <div className="desk-next">
                <Button kind="primary" disabled={busy} onClick={primary.run}>{primary.label}</Button>
              </div>}
              {audit?.status === "mismatch" && <a className="desk-link" href="#dispatch">К заданию бригады</a>}
              {approved && (state === "assignment" || state === "invoice" || state === "approval") &&
                <a className="desk-link" href="#visit-manager" onClick={() => setShowVisit(true)}>Управлять записью</a>}
            </div>
            {showVisit && <div id="visit-manager" className="desk-visit">
              <VisitPicker key={offer?.revision} managerPath={`/manager/leads/${lead.id}/visit`} onChange={() => {
                void api<Lead>(`/manager/leads/${lead.id}`).then(onUpdate).catch(onReload);
              }} />
            </div>}
            {lead.service.id === "cleaning" && state !== "budget" && <div className="desk-card is-estimate">
              <div className="desk-card-head">
                <h3>{shownApproval ? "Подтверждённая смета" : estimate ? "Смета на согласовании" : "Смета и сверка"}</h3>
                {estimate && <strong>{money(estimate.total)}</strong>}
              </div>
              {estimate ? <p>{estimate.area} м² · окон {estimate.windows}{offer ? ` · версия ${offer.revision}` : ""}</p>
                : <p>Состав работ, версия сметы и задание бригаде.</p>}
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
                {state === "missing" && lead.status === "new" &&
                  <Button disabled={busy} onClick={() => void apply("clarify")}>Отметить запрос уточнений</Button>}
                {primary?.label !== "Внести ответ клиента" &&
                  <Button disabled={busy} onClick={() => changeEditing(true)}>Уточнить данные</Button>}
                <Button kind="text" disabled={busy} onClick={() => void apply("close")}>Закрыть заявку</Button>
              </>}
              <Button kind="text" onClick={() => void copy(false)}>Скопировать выжимку</Button>
            </div>}
          </>}
          {deskTab === "estimate" && <div className="desk-card is-estimate">
            <h3>{shownApproval ? "Подтверждённая смета" : estimate ? "Смета на согласовании" : "Текущая оценка"}</h3>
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
      </SmoothRegion>
      {clipboard && <label className="label copy-box"><span>Текст для копирования</span>
        <textarea readOnly value={clipboard} onFocus={(event) => event.target.select()} /></label>}
      {notice && <p className="notice positive manager-reveal" role="status">{notice}</p>}
    </aside>
    <div className="lead-document panel pad">
      <div className="detail-head"><div className="detail-title">
        <p className="context">{leadNumber(lead.number)} · {lead.customer}</p>
        <h2>{lead.service.name}</h2>
      </div></div>
      <p className="lead-meta">{timestamp(lead.created)} <span aria-hidden="true">·</span> {modeLabels[lead.mode]}</p>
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
              <td>{entry?.value ? display(field, entry.value) : <span className="muted">Не указано</span>}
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
  </article>;
}
