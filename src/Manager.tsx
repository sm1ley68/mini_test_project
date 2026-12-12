import { useEffect, useRef, useState, type FormEvent } from "react";
import { api, ApiError, display, leadNumber, message, money, timestamp, type Lead, type LeadAction } from "./api";
import { Alert, Button, FieldInput, Price, origin } from "./components";

type Filter = "all" | "ready" | "review" | "accepted" | "closed";
const filters: Record<Filter, string> = { all: "Все", ready: "Готовы", review: "Уточнить", accepted: "В работе", closed: "Закрыты" };
const eventLabels: Record<LeadAction | "submitted", string> = {
  submitted: "Заявка получена", edit: "Параметры уточнены", accept: "Взята в работу",
  clarify: "Запрошено уточнение", close: "Закрыта", reopen: "Возвращена в очередь",
};
const modeLabels = {
  polza: "Разбор через Polza.ai", rules: "Локальный разбор", manual: "Ручной ввод", fallback: "Локальный разбор при сбое ИИ",
};

function leadState(lead: Lead): Exclude<Filter, "all"> {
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

function missingLabels(lead: Lead) {
  return lead.service.fields.filter((field) => lead.summary.missing.includes(field.key)).map((field) => field.label);
}

function nextStep(lead: Lead) {
  if (lead.status === "closed") return "Заявка закрыта.";
  if (!lead.summary.ready) return "Уточнить у клиента: " + missingLabels(lead).join(", ").toLowerCase() + ".";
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
  const [selected, setSelected] = useState("");
  const [filter, setFilter] = useState<Filter>("all");
  const [query, setQuery] = useState("");
  const [revision, setRevision] = useState(0);
  const [paused, setPaused] = useState(false);
  const detail = useRef<HTMLElement>(null);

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
  const needle = query.trim().toLowerCase();
  const shown = all.filter((lead) =>
    (filter === "all" || leadState(lead) === filter) &&
    [String(lead.number), lead.service.name, lead.customer, lead.text].some((value) => value.toLowerCase().includes(needle)),
  );
  const current = shown.find((lead) => lead.id === selected) ?? shown[0];
  const readyAtIntake = all.filter((lead) => lead.readyAtIntake).length;
  const clarifications = all.reduce((sum, lead) => sum + lead.clarifications, 0);

  function choose(id: string) {
    setSelected(id);
    setPaused(false);
    if (window.matchMedia("(max-width: 760px)").matches) {
      detail.current?.scrollIntoView({ block: "start" });
    }
  }

  return <>
    <header className="page-head">
      <div><p className="context">Кабинет менеджера</p><h1>Очередь заявок</h1>
        <p>Параметры заказа, источник каждого поля и следующий шаг.</p></div>
      <Button onClick={() => setRevision((value) => value + 1)} disabled={paused}>Обновить</Button>
    </header>
    <Alert text={error} />
    {leads && <div className="stats" aria-label="Последние 200 заявок">
      <p className="stat"><strong>{all.length}</strong><span>Последние заявки</span></p>
      <p className="stat"><strong>{all.length ? Math.round(100 * readyAtIntake / all.length) + "%" : "—"}</strong><span>Готовы при получении</span></p>
      <p className="stat"><strong>{all.length ? (clarifications / all.length).toLocaleString("ru-RU", { maximumFractionDigits: 2 }) : "—"}</strong><span>Уточнений на заявку</span></p>
    </div>}
    <div className="manager-grid">
      <section className="panel queue" aria-label="Список заявок">
        <div className="queue-head">
          <label className="label"><span className="visually-hidden">Поиск по заявкам</span><input
            type="search" placeholder="Поиск по заявкам" value={query} onChange={(event) => {
              setQuery(event.target.value); setPaused(false);
            }} /></label>
          <div className="filters" aria-label="Статус заявки">{(Object.keys(filters) as Filter[]).map((key) =>
            <button type="button" className={key === filter ? "choice active" : "choice"} key={key}
              aria-pressed={key === filter} onClick={() => { setFilter(key); setPaused(false); }}>{filters[key]}</button>)}
          </div>
        </div>
        {shown.map((lead) => <button className={`queue-row ${lead.id === current?.id ? "selected" : ""}`} type="button"
          key={lead.id} aria-pressed={lead.id === current?.id} onClick={() => choose(lead.id)}>
          <div className="row-head"><strong>{lead.customer}</strong><Status lead={lead} /></div>
          <span>{lead.service.name}</span><small>{leadNumber(lead.number)} · {timestamp(lead.created)}</small>
        </button>)}
        {shown.length === 0 && <p className="empty">{!leads ? (error || "Загружаем заявки…") : all.length ? "Заявок по этому фильтру нет." : "Новые заявки появятся здесь."}</p>}
      </section>
      <section ref={detail} className="panel" aria-label="Выжимка заявки">
        {current ? <LeadDetail key={current.id} lead={current} onEdit={setPaused}
          onLogout={onLogout} onReload={() => { setPaused(false); setRevision((value) => value + 1); }}
          onUpdate={(result) => setLeads((items) => items?.map((item) => item.id === result.id ? result : item))} />
          : <p className="empty">Выжимка откроется здесь. <a href="/">Открыть форму клиента</a></p>}
      </section>
    </div>
  </>;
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
    const text = questions
      ? [`Здравствуйте! Пишу по заявке ${leadNumber(lead.number)}. Подскажите, пожалуйста:`,
        ...missingLabels(lead).map((label) => "• " + label)].join("\n")
      : [`Заявка ${leadNumber(lead.number)} · ${lead.customer} · ${lead.contact}`,
        requestSummary(lead), lead.summary.quote ? "Предварительно " + money(lead.summary.quote.total) : "Цена требует подтверждения.",
        nextStep(lead)].join("\n");
    setNotice("");
    setClipboard("");
    try {
      await navigator.clipboard.writeText(text);
      setNotice(questions ? "Вопросы скопированы." : "Выжимка скопирована.");
    } catch {
      setClipboard(text);
    }
  }

  return <article className="pad">
    <div className="detail-head"><div className="detail-title">
      <p className="context">{leadNumber(lead.number)} · {lead.service.name}</p><h2>Выжимка для менеджера</h2>
    </div><Status lead={lead} /></div>
    <div className="brief"><strong>{requestSummary(lead)}</strong><p><b>Следующий шаг.</b> {nextStep(lead)}</p></div>
    <Alert text={error} />
    <table className="facts"><tbody>
      <tr><th scope="row">Клиент</th><td><strong>{lead.customer}</strong><br />{lead.contact}</td></tr>
      {lead.service.fields.map((field) => {
        const entry = lead.fields[field.key];
        return (entry?.value || field.required) && <tr key={field.key}>
          <th scope="row">{field.label}</th>
          <td>{entry?.value ? display(field, entry.value) : <span className="status wait">Нужно уточнить</span>}
            {entry?.value && <small>{origin(entry)}</small>}
          </td>
        </tr>;
      })}
    </tbody></table>
    <Price service={lead.service} quote={lead.summary.quote} />
    <details className="source"><summary>Исходный запрос клиента</summary>
      <p className="source-text">{lead.text || "Клиент заполнил поля вручную."}</p><small>{modeLabels[lead.mode]}</small>
    </details>
    <details className="source"><summary>История заявки</summary>
      <ol className="history">{lead.events.map((event, index) =>
        <li key={index}><span>{eventLabels[event.action]}</span><time dateTime={event.at}>{timestamp(event.at)}</time></li>)}</ol>
    </details>
    {editing ? <form onSubmit={(event) => { event.preventDefault(); void apply("edit"); }}>
      <h3>Уточнить данные</h3>
      <div className="input-grid">
        {lead.service.fields.map((field) => <FieldInput key={field.key} field={field} date={lead.date}
          value={values[field.key] ?? ""} detail={origin(lead.fields[field.key])}
          onChange={(value) => setValues({ ...values, [field.key]: value })} />)}
      </div>
      <div className="controls"><Button type="submit" kind="primary" disabled={busy}>Сохранить</Button>
        <Button onClick={() => changeEditing(false)} disabled={busy}>Отмена</Button></div>
    </form> : <div className="controls">
      {lead.status === "closed" ? <Button disabled={busy} onClick={() => void apply("reopen")}>Вернуть в очередь</Button> : <>
        {lead.summary.ready && lead.status !== "accepted" &&
          <Button kind="primary" disabled={busy} onClick={() => void apply("accept")}>Взять в работу</Button>}
        {!lead.summary.ready && <>
          <Button disabled={busy} onClick={() => void copy(true)}>Скопировать вопросы</Button>
          {lead.status === "new" && <Button disabled={busy} onClick={() => void apply("clarify")}>Отметить запрос уточнений</Button>}
        </>}
        <Button disabled={busy} onClick={() => changeEditing(true)}>Уточнить данные</Button>
        <Button kind="text" disabled={busy} onClick={() => void apply("close")}>Закрыть заявку</Button>
      </>}
      <Button kind="text" onClick={() => void copy(false)}>Скопировать выжимку</Button>
    </div>}
    {clipboard && <label className="label copy-box"><span>Текст для копирования</span>
      <textarea readOnly value={clipboard} onFocus={(event) => event.target.select()} /></label>}
    {notice && <p className="notice positive" role="status">{notice}</p>}
  </article>;
}
