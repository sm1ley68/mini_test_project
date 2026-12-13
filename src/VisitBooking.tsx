import { useEffect, useRef, useState, type FormEvent } from "react";
import { api, message, type VisitBooking, type VisitView } from "./api";
import { Alert, Button, CustomerAction } from "./components";
import { focusWithoutJump, UpdateIndicator } from "./motion";

export function businessDay(value: string, timeZone: string) {
  return new Intl.DateTimeFormat("sv-SE", { timeZone, dateStyle: "short" }).format(new Date(value));
}

export function calendarDate(day: string, short = false) {
  return new Intl.DateTimeFormat("ru-RU", {
    timeZone: "UTC", weekday: short ? "short" : "long", day: "numeric", month: short ? "short" : "long",
  }).format(new Date(day + "T12:00:00Z"));
}

export function visitHours(start: string, end: string, timeZone: string) {
  const clock = new Intl.DateTimeFormat("ru-RU", { timeZone, hour: "2-digit", minute: "2-digit" });
  return `${clock.format(new Date(start))}–${clock.format(new Date(end))}`;
}

export function visitDates(booking: VisitBooking, timeZone: string) {
  const { start, end } = booking.slot;
  return `${calendarDate(businessDay(start, timeZone))} · ${visitHours(start, end, timeZone)}`;
}

export function durationLabel(minutes: number) {
  const hours = Math.floor(minutes / 60);
  const rest = minutes % 60;
  return [hours && `${hours} ч`, rest && `${rest} мин`].filter(Boolean).join(" ") || "0 мин";
}

export function VisitPicker({ token }: { token: string }) {
  const [view, setView] = useState<VisitView>();
  const [day, setDay] = useState("");
  const [from, setFrom] = useState("");
  const [slotID, setSlotID] = useState("");
  const [revision, setRevision] = useState(0);
  const [busy, setBusy] = useState(false);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const confirmedHeading = useRef<HTMLHeadingElement>(null);
  const justBooked = useRef(false);
  const path = `/estimates/${token}/visit`;

  useEffect(() => {
    let active = true;
    api<VisitView>(path + (from ? `?from=${encodeURIComponent(from)}` : "")).then((result) => {
      if (!active) return;
      setView(result);
      setSlotID("");
      setDay((previous) => {
        const zone = result.timeZone;
        if (!zone) return "";
        const first = result.slots?.[0];
        const selected = result.slots?.some((slot) => businessDay(slot.start, zone) === previous);
        return selected ? previous : first ? businessDay(first.start, zone) : "";
      });
    }).catch((failure) => {
      if (active) setError(message(failure));
    }).finally(() => { if (active) setLoading(false); });
    return () => { active = false; };
  }, [path, from, revision]);

  useEffect(() => {
    if (!view?.booking || !justBooked.current) return;
    justBooked.current = false;
    focusWithoutJump(confirmedHeading.current, "center");
  }, [view?.booking]);

  function refresh(start = from, clearError = true) {
    setLoading(true);
    if (clearError) setError("");
    setFrom(start);
    setRevision((value) => value + 1);
  }

  async function book(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!view || !slotID || busy || loading) return;
    setBusy(true);
    setError("");
    try {
      const booking = await api<VisitBooking>(path, "POST", { slotId: slotID });
      justBooked.current = true;
      setView({ ...view, booking });
    } catch (failure) {
      setError(message(failure));
      refresh(from, false);
    } finally { setBusy(false); }
  }

  const timeZone = view?.timeZone ?? "Europe/Moscow";
  const days = [...new Set(view?.slots?.map((slot) => businessDay(slot.start, timeZone)))];
  const slots = view?.slots?.filter((slot) => businessDay(slot.start, timeZone) === day) ?? [];
  const choice = slots.find((slot) => slot.id === slotID);
  if (view?.booking) return <section className="visit-panel notice positive visit-confirmed" aria-label="Запись на выезд" role="status">
    <span className="visit-success-mark" aria-hidden="true">✓</span>
    <h3 ref={confirmedHeading} tabIndex={-1}>Выезд забронирован</h3>
    <p>{visitDates(view.booking, timeZone)} · {view.booking.slot.crew}</p>
  </section>;
  if (view && !view.enabled) return <p className="notice">Время визита согласует менеджер.</p>;
  if (view?.unsupported) return <p className="notice">Для этого объёма работ бригаду подберёт менеджер.</p>;

  const pending = loading || busy;
  return <section className="visit-panel" aria-label="Запись на выезд">
    {view && pending && <UpdateIndicator>{busy ? "Бронируем время…" : "Проверяем свободное время в CRM…"}</UpdateIndicator>}
    <h3>Выберите время выезда</h3>
    {!!view?.durationMinutes && <p className="visit-duration">
      Уборка займёт около <strong>{durationLabel(view.durationMinutes)}</strong>. Время в пути учтено в расписании бригады.
    </p>}
    <Alert text={error} />
    {loading && !view && <p className="muted motion-pending" role="status">Проверяем свободное время в CRM…</p>}
    {view?.range && <label className="label visit-date">
      <span>Искать с даты</span>
      <input type="date" min={view.today} max={view.lastDay} value={(loading && from) || view.range.from} disabled={pending}
        onChange={(event) => { if (event.target.value) refresh(event.target.value); }} />
    </label>}
    {view?.range && (!days.length
      ? <p className="muted">На эти даты нет свободных окон. Попробуйте выбрать другой день.</p>
      : <form onSubmit={book} aria-busy={pending}>
        <div className="visit-days" role="group" aria-label="Дни со свободным временем">
          {days.map((choice) => <button key={choice} type="button" className={`choice ${choice === day ? "active" : ""}`}
            aria-pressed={choice === day} disabled={pending} onClick={() => { setDay(choice); setSlotID(""); }}>{calendarDate(choice, true)}</button>)}
        </div>
        <fieldset className="visit-slots">
          <legend className="visually-hidden">Свободное время</legend>
          {slots.map((slot) => <label className="visit-slot" key={slot.id}>
            <input type="radio" name="visit-slot" value={slot.id} checked={slotID === slot.id} disabled={pending}
              onChange={() => setSlotID(slot.id)} />
            <span><strong>{visitHours(slot.start, slot.end, timeZone)}</strong> <small>{slot.crew}</small></span>
          </label>)}
        </fieldset>
        <CustomerAction label="Забронировать выезд" caption={choice ? calendarDate(day, true) : "Запись на выезд"}
          detail={choice ? visitHours(choice.start, choice.end, timeZone) : "Выберите время"} disabled={!choice || pending} />
      </form>)}
    {error && !loading && <Button onClick={() => refresh()}>Обновить время</Button>}
  </section>;
}

export function ManagerVisit({ id }: { id: string }) {
  const [data, setData] = useState<VisitView>();
  const [error, setError] = useState("");
  useEffect(() => {
    let active = true;
    function check() {
      api<VisitView>(`/manager/leads/${id}/visit`).then((result) => {
        if (active) { setData(result); setError(""); }
      }).catch((failure) => { if (active) setError(message(failure)); });
    }
    check();
    const timer = window.setInterval(() => { if (!document.hidden) check(); }, 15000);
    return () => { active = false; window.clearInterval(timer); };
  }, [id]);
  if (error) return <p>{error}</p>;
  if (!data) return <p>Проверяем запись в CRM…</p>;
  if (!data.enabled) return <p>Согласуйте время выезда с клиентом.</p>;
  return <>
    {data.booking
      ? <p><strong>Выезд забронирован</strong><br />{visitDates(data.booking, data.timeZone ?? "Europe/Moscow")} · {data.booking.slot.crew}</p>
      : <p>Записи на выезд в CRM пока нет.</p>}
    <a className="desk-link" href="/schedule">Открыть расписание CRM</a>
  </>;
}
