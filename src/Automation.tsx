import { useEffect, useState, type FormEvent } from "react";
import { api, leadNumber, message, money } from "./api";
import { Alert, Button } from "./components";

type Rule = { version: number; rate: number; minutes: number; unknownType: "ask" | "manager" };
type Example = {
  leadId: string; number: number; text: string; evidence: string; reason: string; tariff: number; demo?: boolean;
  oven?: { kind?: string; count?: number };
};
type Group = { category: string; code: string; count: number };
type Decision = { status: "estimate" | "question" | "manager"; reason: string; total?: number };
type Replay = {
  id: string; rule: number; tariffVersion: number; rows: { example: Example; before: Decision; after: Decision; control?: boolean }[];
};
type State = { groups: Group[]; active: Rule | null; draft: Rule | null; replay?: Replay; demo: boolean };

const endpoint = "/manager/automation";
const ovenCode = "oven_inside";
const ovenGroup = "missing_rate/oven_inside";
const categories: Record<string, string> = {
  missing_rate: "В прайсе нет ставки",
  missing_data: "Не хватает данных от клиента",
  manager_decision: "Нужно решение менеджера",
};
const labels: Record<string, string> = {
  oven_inside: "Мытьё духовки изнутри", other_work: "Другие работы вне прайса", cleaning_rate: "Вид уборки",
  kind: "Вид уборки", area: "Площадь", date: "Дата визита", address: "Адрес", window_count: "Число окон",
  oven_type: "Тип духовки", oven_count: "Число духовок", oven_industrial: "Промышленная духовка",
  oven_quantity: "Объём мойки духовок", budget: "Обязательные работы дороже бюджета", diagnosis: "Диагностика техники",
};
const outcome = { estimate: "Смета", question: "Уточнение", manager: "Менеджер" };
const groupKey = (group: Group) => `${group.category}/${group.code}`;

function Result({ value }: { value: Decision }) {
  return <div className="automation-result">
    <span className={`status ${value.status === "estimate" ? "good" : "wait"}`}>{outcome[value.status]}</span>
    {value.total !== undefined && <strong>{money(value.total)}</strong>}
    <small>{value.reason}</small>
  </div>;
}

export function Automation() {
  const [data, setData] = useState<State>();
  const [selected, setSelected] = useState("");
  const [examples, setExamples] = useState<Example[]>();
  const [rate, setRate] = useState("1200");
  const [minutes, setMinutes] = useState("30");
  const [unknownType, setUnknownType] = useState<Rule["unknownType"]>("ask");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");

  function apply(state: State) {
    setData(state);
    setSelected((old) => old || (state.groups.some((group) => groupKey(group) === ovenGroup) ? ovenGroup
      : state.groups[0] ? groupKey(state.groups[0]) : ""));
    const rule = state.draft ?? state.active;
    if (rule) {
      setRate(String(rule.rate / 100));
      setMinutes(String(rule.minutes));
      setUnknownType(rule.unknownType);
    }
  }

  useEffect(() => {
    let active = true;
    api<State>(endpoint).then((state) => { if (active) apply(state); })
      .catch((failure) => { if (active) setError(message(failure)); });
    return () => { active = false; };
  }, []);

  const group = data?.groups.find((item) => groupKey(item) === selected);
  const groupCount = group?.count;
  useEffect(() => {
    if (!selected) return;
    let active = true;
    const [category, code] = selected.split("/");
    const params = new URLSearchParams({ category, code });
    api<Example[]>(`${endpoint}/examples?${params}`).then((items) => { if (active) setExamples(items); })
      .catch((failure) => { if (active) setError(message(failure)); });
    return () => { active = false; };
  }, [selected, groupCount]);

  async function run(action: () => Promise<void>) {
    setBusy(true);
    setError("");
    setNotice("");
    try { await action(); }
    catch (failure) { setError(message(failure)); }
    finally { setBusy(false); }
  }

  const price = Math.round(Number(rate) * 100);
  const expectedMinutes = Number(minutes);
  const draft = data?.draft;
  const saved = !!draft && draft.rate === price && draft.minutes === expectedMinutes && draft.unknownType === unknownType;
  const editable = selected === ovenGroup && !!group;
  const report = saved ? data?.replay : undefined;
  const comparisons = report?.rows.filter((row) => !row.control) ?? [];
  const count = (status: Decision["status"]) => comparisons.filter((row) => row.after.status === status).length;
  const unlocked = comparisons.filter((row) => row.before.status !== "estimate" && row.after.status === "estimate").length;

  function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    void run(async () => {
      const savedDraft = await api<Rule>(endpoint + "/draft", "POST", { version: draft?.version ?? 0, rate: price, minutes: expectedMinutes, unknownType });
      setData((state) => state && { ...state, draft: savedDraft, replay: undefined });
      setNotice("Черновик сохранён.");
    });
  }

  return <>
    <header className="page-head automation-head">
      <div><p className="context">Автоматизация</p><h1>Почему заявки уходят менеджеру</h1>
        <p>Откройте причину передачи, проверьте правило расчёта на прошлых заявках и включите его для новых.</p></div>
      <div className="controls">
        <Button disabled={busy} onClick={() => void run(async () => apply(await api<State>(endpoint)))}>Обновить</Button>
        {data?.demo && !data.groups.some((item) => item.code === ovenCode) && <Button kind="primary" disabled={busy}
          onClick={() => void run(async () => {
            await api(endpoint + "/demo", "POST", {});
            setSelected(ovenGroup);
            apply(await api<State>(endpoint));
          })}>Загрузить демо-примеры</Button>}
      </div>
    </header>
    <Alert text={error} />
    {notice && <p className="notice positive" role="status">{notice}</p>}
    {!data && !error && <p className="notice">Загружаем причины передачи…</p>}
    {data && <div className="automation-layout">
      <aside className="panel pad automation-inbox">
        <h2>Причины передачи</h2>
        {Object.entries(categories).map(([category, label]) => <section key={category}>
          <h3>{label}</h3>
          {data.groups.filter((item) => item.category === category).map((item) =>
            <button type="button" className={`automation-group ${groupKey(item) === selected ? "active" : ""}`}
              key={groupKey(item)} aria-pressed={groupKey(item) === selected}
              onClick={() => { if (groupKey(item) !== selected) { setExamples(undefined); setSelected(groupKey(item)); } }}>
              <span>{labels[item.code] ?? label}</span><strong>{item.count}</strong>
            </button>)}
          {!data.groups.some((item) => item.category === category) && <p className="muted">Заявок пока нет</p>}
        </section>)}
      </aside>
      <div className="automation-content">
        {group ? <section className="panel pad">
          <h2>{labels[group.code] ?? categories[group.category]}</h2>
          <p className="muted">Уникальных заявок · {group.count}</p>
          <div className="automation-examples">
            {examples?.map((item) => <details key={item.leadId}>
              <summary>{leadNumber(item.number)} · {item.evidence || item.text}{item.demo && <small>Демо</small>}</summary>
              <p>{item.text}</p>
              {item.oven && <p>Тип · {item.oven.kind === "household" ? "Бытовая" : item.oven.kind === "industrial" ? "Промышленная" : "Не указан"} · Количество · {item.oven.count || "Не указано"}</p>}
              <p className="muted">{item.reason} Версия прайса {item.tariff}.</p>
              <a href={`/manager?lead=${item.leadId}`}>Открыть заявку</a>
            </details>)}
          </div>
        </section> : <p className="notice">Здесь появятся причины после передачи заявок менеджеру.</p>}
        {editable && <section className="panel pad">
          <div className="automation-rule-head">
            <div><h2>Правило расчёта</h2>
              <p className="muted">{data.active
                ? `Действует версия ${data.active.version} · ${money(data.active.rate)} за штуку · ${data.active.minutes} мин`
                : "Ставка для этой работы пока не включена."}</p></div>
            {draft && <span className="status wait">Черновик {draft.version}</span>}
          </div>
          <form onSubmit={save}>
            <div className="input-grid">
              <label className="label"><span>Цена за бытовую духовку, ₽</span>
                <input type="number" required min="0.01" max="100000" step="0.01" value={rate}
                  onChange={(event) => setRate(event.target.value)} /></label>
              <label className="label"><span>Минут на одну духовку</span>
                <input type="number" required min="5" max="240" value={minutes}
                  onChange={(event) => setMinutes(event.target.value)} /></label>
              <label className="label"><span>Если тип духовки неизвестен</span>
                <select value={unknownType} onChange={(event) => setUnknownType(event.target.value === "manager" ? "manager" : "ask")}>
                  <option value="ask">Спросить клиента</option><option value="manager">Передать менеджеру</option>
                </select></label>
            </div>
            <p className="muted">Бытовая и количество известно — рассчитать. Количество неизвестно — спросить. Промышленная — передать менеджеру.</p>
            <div className="controls">
              <Button type="submit" disabled={busy || saved}>Сохранить черновик</Button>
              <Button kind="primary" disabled={busy || !saved} onClick={() => draft && void run(async () => {
                const replay = await api<Replay>(endpoint + "/check", "POST", { version: draft.version });
                setData((state) => state && { ...state, replay });
              })}>Проверить на прошлых заявках</Button>
            </div>
          </form>
        </section>}
        {editable && report && <section className="panel pad automation-report">
          <div className="automation-rule-head"><div><h2>Проверка на истории</h2>
            <p className="muted">Новых автоматических расчётов · {unlocked}. Прайс {report.tariffVersion}. Проверено прошлых заявок · {comparisons.length}.</p>
          </div><Button kind="primary" disabled={busy} onClick={() => void run(async () => {
            try {
              await api(endpoint + "/publish", "POST", { version: report.rule, replayId: report.id });
              apply(await api<State>(endpoint));
              setNotice("Правило включено для новых заявок.");
            } catch (failure) {
              setData((state) => state && { ...state, replay: undefined });
              throw failure;
            }
          })}>Включить правило</Button></div>
          <div className="automation-counts">
            <strong>Рассчитаем · {count("estimate")}</strong><strong>Уточним · {count("question")}</strong>
            <strong>Менеджеру · {count("manager")}</strong>
          </div>
          <div className="automation-comparison-head" aria-hidden="true"><span>Запрос</span><span>Сейчас</span><span>С черновиком</span></div>
          {report.rows.map((row, index) => <article className="automation-comparison" key={row.example.leadId || String(index)}>
            <div><strong>{row.control ? "Контрольный пример" : leadNumber(row.example.number)}{row.example.demo && !row.control ? " · демо" : ""}</strong>
              <p>{row.example.text}</p></div>
            <div><small className="automation-mobile-label">Сейчас</small><Result value={row.before} /></div>
            <div><small className="automation-mobile-label">С черновиком</small><Result value={row.after} /></div>
          </article>)}
        </section>}
      </div>
    </div>}
  </>;
}
