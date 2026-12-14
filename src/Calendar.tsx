import { useEffect, useState } from "react";
import { api, leadNumber, message, type Schedule } from "./api";
import { Alert, Button } from "./components";
import { SmoothRegion, UpdateIndicator } from "./motion";
import { businessDay, calendarDate, durationLabel, visitHours } from "./VisitBooking";

function offset(day: string, delta: number) {
  const date = new Date(day + "T12:00:00Z");
  date.setUTCDate(date.getUTCDate() + delta);
  return date.toISOString().slice(0, 10);
}

const slotStatus: Record<string, string> = { free: "Свободно", booked: "Записано", past: "Прошло", blocked: "Закрыто" };

export function Calendar() {
  const [agenda, setAgenda] = useState<Schedule>();
  const [from, setFrom] = useState("");
  const [busy, setBusy] = useState(true);
  const [retry, setRetry] = useState(0);
  const [error, setError] = useState("");

  useEffect(() => {
    let active = true;
    api<Schedule>("/manager/schedule" + (from ? `?from=${encodeURIComponent(from)}` : "")).then((result) => {
      if (active) setAgenda(result);
    }).catch((failure) => {
      if (active) setError(message(failure));
    }).finally(() => { if (active) setBusy(false); });
    return () => { active = false; };
  }, [from, retry]);

  function load(start = from) {
    setBusy(true);
    setError("");
    setFrom(start);
    setRetry((value) => value + 1);
  }

  const range = agenda?.range;
  const today = agenda?.today ?? "";
  const lastDay = agenda?.lastDay ?? "";
  const zone = agenda?.timeZone ?? "Europe/Moscow";
  const groups = new Map<string, Schedule["entries"]>();
  for (const entry of agenda?.entries ?? []) {
    const day = businessDay(entry.slot.start, zone);
    const entries = groups.get(day) ?? [];
    entries.push(entry);
    groups.set(day, entries);
  }
  const days: string[] = [];
  if (range) {
    for (let day = range.from; day <= range.to; day = offset(day, 1)) days.push(day);
  }

  return <>
    <header className="page-head calendar-head">
      <div><p className="context">Кабинет менеджера</p><h1>Расписание выездов</h1>
        <p>Записи и загрузка бригад по данным CRM.</p></div>
      <Button onClick={() => load()} disabled={busy}>Обновить</Button>
    </header>
    <SmoothRegion>
      <Alert text={error} />
      {agenda?.enabled === false && <p className="notice">Расписание CRM не подключено.</p>}
      {agenda?.enabled && range && <div className="calendar-toolbar panel">
        {busy && <UpdateIndicator>Загружаем расписание…</UpdateIndicator>}
        <label className="label"><span>Начало периода</span>
          <input type="date" min={today} max={lastDay} value={(busy && from) || range.from} disabled={busy}
            onChange={(event) => { if (event.target.value) load(event.target.value); }} />
        </label>
        <div className="calendar-nav">
          <Button onClick={() => { const previous = offset(range.from, -7); load(previous < today ? today : previous); }}
            disabled={busy || range.from <= today}>Назад</Button>
          <Button onClick={() => load(offset(range.from, 7))} disabled={busy || range.to >= lastDay}>Вперёд</Button>
        </div>
        <p className="muted">{zone}</p>
      </div>}
      {busy && !agenda && <p className="notice motion-pending" role="status">Загружаем расписание…</p>}
      {agenda?.enabled && <div className="calendar-grid" aria-busy={busy}>
        {days.map((day) => <section key={day} className="calendar-day panel">
          <h2>{calendarDate(day, true)}</h2>
          {agenda.loads?.filter((load) => load.day === day).map((load) => {
            const used = load.workMinutes + load.travelMinutes;
            return <div key={load.crew} className="calendar-load">
              <div><strong>{load.crew}</strong><span>{durationLabel(used)} / {durationLabel(load.capacityMinutes)}</span></div>
              <meter min={0} max={load.capacityMinutes} value={Math.min(used, load.capacityMinutes)}
                aria-label={`Загрузка · ${load.crew}, ${calendarDate(day, true)}`} />
              <small>Уборка {durationLabel(load.workMinutes)} · дорога {durationLabel(load.travelMinutes)}</small>
            </div>;
          })}
          {(groups.get(day) ?? []).length === 0 && <p className="muted">Выездов нет</p>}
          {(groups.get(day) ?? []).map(({ slot, state, number, orderId, repeat }) => <article key={slot.id} className="calendar-slot">
            <div className="calendar-slot-time">
              <strong>{visitHours(slot.start, slot.end, zone)}</strong>
              <span>{slot.crew}</span>
              {repeat && <span>Повторный выезд</span>}
            </div>
            {number && orderId ? <a className="calendar-link" href={`/manager?lead=${encodeURIComponent(orderId)}`}>
              Заявка {leadNumber(number)}
            </a> : <span className={`status ${state === "booked" ? "good" : "neutral"}`}>
              {number ? `Заявка ${leadNumber(number)}` : slotStatus[state] ?? "Недоступно"}
            </span>}
          </article>)}
        </section>)}
      </div>}
    </SmoothRegion>
  </>;
}
