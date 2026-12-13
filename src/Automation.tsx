import { useEffect, useState, type FormEvent } from "react";
import { api, leadNumber, message, money } from "./api";
import { Alert, Button } from "./components";
import { SmoothRegion, UpdateIndicator } from "./motion";

type Rule = {
  version: number; code: string; label: string; rate: number; minutes: number; basis: "fixed" | "unit"; unit: string;
  aliases?: string[]; variant?: string; maxCount: number; unknownType: "ask" | "manager";
  unknownCount: "ask" | "manager"; allowDeferral: boolean;
};
type RuleForm = {
  label: string; rate: string; minutes: string; basis: Rule["basis"]; unit: string; aliases: string; variant: string;
  maxCount: string; unknownType: Rule["unknownType"]; unknownCount: Rule["unknownCount"]; allowDeferral: boolean;
};
type Example = {
  leadId: string; number: number; text: string; evidence: string; reason: string; tariff: number; demo?: boolean;
  extra?: { variant?: string; count?: number };
  oven?: { kind?: string; count?: number };
};
type Group = { category: string; code: string; count: number; label?: string; editable: boolean };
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

async function fetchGroup(key: string) {
  const [category, code = ""] = key.split("/");
  const params = new URLSearchParams({ category, code });
  return Promise.all([api<State>(endpoint + "?code=" + encodeURIComponent(code)),
    key ? api<Example[]>(`${endpoint}/examples?${params}`) : Promise.resolve([])]);
}

export function Automation() {
  const [data, setData] = useState<State>();
  const [selected, setSelected] = useState("");
  const [pendingGroup, setPendingGroup] = useState("");
  const [examples, setExamples] = useState<Example[]>([]);
  const [form, setForm] = useState<RuleForm>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");

  function variantLabel(value?: string) {
    return value === "household" ? "бытовая" : value === "industrial" ? "промышленная" : value ?? "";
  }

  function apply(state: State, key: string, sources: Example[]) {
    setData(state);
    setSelected(key);
    setExamples(sources);
    const group = state.groups.find((item) => groupKey(item) === key);
    const rule = state.draft ?? state.active;
    if (!group?.editable) { setForm(undefined); return; }
    const oven = group.code === ovenCode;
    setForm({
      label: rule?.label || group.label || labels[group.code] || "",
      rate: rule ? String(rule.rate / 100) : oven ? "1200" : "",
      minutes: rule ? String(rule.minutes) : oven ? "30" : "",
      unit: rule?.unit || "шт.",
      basis: rule?.basis || "unit",
      aliases: rule?.aliases?.join("\n") ?? (oven ? "" : sources[0]?.evidence ?? ""),
      variant: rule ? variantLabel(rule.variant) : oven ? "бытовая" : "",
      maxCount: rule ? String(rule.maxCount) : "10",
      unknownType: rule?.unknownType ?? "ask",
      unknownCount: rule?.unknownCount ?? "ask",
      allowDeferral: rule?.allowDeferral ?? true,
    });
  }

  async function reload(key: string, isCurrent = () => true) {
    const [state, sources] = await fetchGroup(key);
    if (!isCurrent()) return;
    if (!key && state.groups[0]) {
      const first = groupKey(state.groups.find((item) => item.editable) ?? state.groups[0]);
      const [groupState, groupExamples] = await fetchGroup(first);
      if (isCurrent()) apply(groupState, first, groupExamples);
    } else {
      apply(state, key, sources);
    }
  }

  useEffect(() => {
    let active = true;
    void reload("", () => active).catch((failure) => { if (active) setError(message(failure)); });
    return () => { active = false; };
  }, []);

  const group = data?.groups.find((item) => groupKey(item) === selected);
  async function run(action: () => Promise<void>) {
    setBusy(true);
    setError("");
    setNotice("");
    try { await action(); }
    catch (failure) { setError(message(failure)); }
    finally { setBusy(false); }
  }

  const code = group?.code ?? "";
  const draft = data?.draft;
  const editable = !!group?.editable && !!form;
  const aliases = form?.aliases.split(/\n+/).map((text) => text.trim()).filter(Boolean) ?? [];
  const price = Math.round(Number(form?.rate) * 100);
  const minutes = Number(form?.minutes);
  const saved = !!draft && !!form && draft.rate === price && draft.minutes === minutes &&
    draft.label === form.label.trim() && draft.basis === form.basis && draft.unit === (form.basis === "fixed" ? "за работу" : form.unit.trim()) &&
    draft.maxCount === (form.basis === "fixed" ? 1 : Number(form.maxCount)) &&
    draft.unknownType === form.unknownType && draft.unknownCount === form.unknownCount &&
    variantLabel(draft.variant) === form.variant.trim().toLowerCase() && draft.allowDeferral === form.allowDeferral &&
    (draft.aliases ?? []).join("\n") === aliases.join("\n");
  const report = saved ? data?.replay : undefined;
  const comparisons = report?.rows.filter((row) => !row.control) ?? [];
  const count = (status: Decision["status"]) => comparisons.filter((row) => row.after.status === status).length;
  const unlocked = comparisons.filter((row) => row.before.status !== "estimate" && row.after.status === "estimate").length;

  function set<K extends keyof RuleForm>(key: K, value: RuleForm[K]) {
    setForm((current) => current && { ...current, [key]: value });
  }

  function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!form) return;
    void run(async () => {
      await api<Rule>(endpoint + "/draft", "POST", {
        ...form, version: draft?.version ?? 0, code, aliases, rate: price, minutes, maxCount: Number(form.maxCount),
      });
      await reload(selected);
      setNotice("Черновик сохранён.");
    });
  }

  return <>
    <header className="page-head automation-head">
      <div><p className="context">Автоматизация</p><h1>Почему заявки уходят менеджеру</h1>
        <p>Откройте причину передачи, проверьте правило расчёта на прошлых заявках и включите его для новых.</p></div>
      <div className="controls">
        <Button disabled={busy || (!data && !error)} onClick={() => void run(() => reload(selected))}>Обновить</Button>
        {data?.demo && !data.groups.some((item) => item.code === "fridge_inside") && <Button kind="primary" disabled={busy}
          onClick={() => void run(async () => {
            await api(endpoint + "/demo", "POST", {});
            await reload(ovenGroup);
          })}>Загрузить демо-примеры</Button>}
      </div>
    </header>
    <Alert text={error} />
    {notice && <p className="notice positive" role="status">{notice}</p>}
    {!data && !error && <p className="notice motion-pending" role="status">Загружаем причины передачи…</p>}
    {data && <div className="automation-layout">
      <aside className="panel pad automation-inbox">
        <h2>Причины передачи</h2>
        {Object.entries(categories).map(([category, label]) => <section key={category}>
          <h3>{label}</h3>
          {data.groups.filter((item) => item.category === category).map((item) =>
            <button type="button" className={`automation-group ${groupKey(item) === (pendingGroup || selected) ? "active" : ""}`}
              key={groupKey(item)} aria-pressed={groupKey(item) === selected}
              disabled={busy}
              onClick={() => {
                const key = groupKey(item);
                if (key === selected) return;
                setPendingGroup(key);
                void run(async () => {
                  try { await reload(key); }
                  finally { setPendingGroup(""); }
                });
              }}>
              <span>{item.label || labels[item.code] || label}</span><strong>{item.count}</strong>
            </button>)}
          {!data.groups.some((item) => item.category === category) && <p className="muted">Заявок пока нет</p>}
        </section>)}
      </aside>
      <div className="automation-content">
        {busy && <UpdateIndicator>Обновляем данные автоматизации…</UpdateIndicator>}
        <div className="automation-content-panels" aria-busy={busy} inert={!!pendingGroup}>
          <SmoothRegion>
            {group ? <section className="panel pad motion-result" key={selected}>
              <h2>{group.label || labels[group.code] || categories[group.category]}</h2>
              <p className="muted">Уникальных заявок · {group.count}</p>
              <div className="automation-examples">
                {examples.map((item) => <details key={item.leadId}>
                  <summary>{leadNumber(item.number)} · {item.evidence || item.text}{item.demo && <small>Демо</small>}</summary>
                  <p>{item.text}</p>
                  {(item.extra || item.oven) && <p>Вариант · {variantLabel(item.extra?.variant ?? item.oven?.kind) || "Не указан"} · Количество · {item.extra?.count ?? item.oven?.count ?? "Не указано"}</p>}
                  <p className="muted">{item.reason} Версия прайса {item.tariff}.</p>
                  <a href={`/manager?lead=${item.leadId}`}>Открыть заявку</a>
                </details>)}
              </div>
            </section> : <p className="notice">Здесь появятся причины после передачи заявок менеджеру.</p>}
          </SmoothRegion>
          <SmoothRegion className="automation-editor">
            {editable && form && <section className="panel pad motion-result" key={selected}>
              <div className="automation-rule-head">
                <div><h2>Правило расчёта</h2>
                  <p className="muted">{data.active
                    ? `Действует версия ${data.active.version} · ${money(data.active.rate)} · ${data.active.unit} · ${data.active.minutes} мин`
                    : "Ставка для этой работы пока не включена."}</p></div>
                {draft && <span className="status wait">Черновик {draft.version}</span>}
              </div>
              <form onSubmit={save}>
                <div className="input-grid">
                  <label className="label"><span>Название в смете</span>
                    <input required minLength={3} maxLength={80} value={form.label} onChange={(event) => set("label", event.target.value)} />
                  </label>
                  <label className="label"><span>Способ расчёта</span>
                    <select value={form.basis} onChange={(event) => set("basis", event.target.value === "fixed" ? "fixed" : "unit")}>
                      <option value="unit">За единицу</option><option value="fixed">Фиксированная цена за работу</option>
                    </select>
                  </label>
                  <label className="label"><span>Цена, ₽</span>
                    <input type="number" required min="0.01" max="100000" step="0.01" value={form.rate} onChange={(event) => set("rate", event.target.value)} />
                  </label>
                  <label className="label"><span>Длительность, мин</span>
                    <input type="number" required min="5" max="240" value={form.minutes} onChange={(event) => set("minutes", event.target.value)} />
                  </label>
                  {form.basis === "unit" && <>
                    <label className="label"><span>Единица расчёта</span>
                      <input required maxLength={16} value={form.unit} onChange={(event) => set("unit", event.target.value)} />
                    </label>
                    <label className="label"><span>Максимальное количество</span>
                      <input type="number" required min="1" max="100" value={form.maxCount} onChange={(event) => set("maxCount", event.target.value)} />
                    </label>
                    <label className="label"><span>Если количество неизвестно</span>
                      <select value={form.unknownCount} onChange={(event) => set("unknownCount", event.target.value === "manager" ? "manager" : "ask")}>
                        <option value="ask">Спросить клиента</option><option value="manager">Передать менеджеру</option>
                      </select>
                    </label>
                  </>}
                  <label className="label"><span>Допустимый вариант</span>
                    <input maxLength={60} placeholder="Любой" value={form.variant} onChange={(event) => set("variant", event.target.value)} />
                  </label>
                  {form.variant.trim() && <label className="label"><span>Если вариант неизвестен</span>
                    <select value={form.unknownType} onChange={(event) => set("unknownType", event.target.value === "manager" ? "manager" : "ask")}>
                      <option value="ask">Спросить клиента</option><option value="manager">Передать менеджеру</option>
                    </select>
                  </label>}
                </div>
                {code !== ovenCode && <label className="label automation-aliases"><span>Фразы для распознавания · одна на строку</span>
                  <textarea required value={form.aliases} onChange={(event) => set("aliases", event.target.value)} rows={3} />
                </label>}
                <label className="order-check"><input type="checkbox" checked={form.allowDeferral}
                  onChange={(event) => set("allowDeferral", event.target.checked)} />Разрешить перенос с согласия клиента</label>
                <div className="controls">
                  <Button type="submit" disabled={busy || saved}>Сохранить черновик</Button>
                  <Button kind="primary" disabled={busy || !saved} onClick={() => draft && void run(async () => {
                    const replay = await api<Replay>(endpoint + "/check", "POST", { version: draft.version });
                    setData((state) => state && { ...state, replay });
                  })}>Проверить на прошлых заявках</Button>
                </div>
              </form>
            </section>}
            {editable && report && <section className="panel pad automation-report motion-result" key={report.id}>
              <div className="automation-rule-head"><div><h2>Проверка на истории</h2>
                <p className="muted">Новых автоматических расчётов · {unlocked}. Прайс {report.tariffVersion}. Проверено прошлых заявок · {comparisons.length}.</p>
              </div><Button kind="primary" disabled={busy} onClick={() => void run(async () => {
                try {
                  await api(endpoint + "/publish", "POST", { version: report.rule, replayId: report.id });
                  await reload(selected);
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
          </SmoothRegion>
        </div>
      </div>
    </div>}
  </>;
}
