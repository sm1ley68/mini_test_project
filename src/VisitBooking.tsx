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

type VisitPickerProps = {
  token?: string; managerPath?: string; repeatTotal?: number; onChange?: () => void;
};

export function VisitPicker({ token, managerPath, repeatTotal, onChange }: VisitPickerProps) {
  const [view, setView] = useState<VisitView>();
  const [day, setDay] = useState("");
  const [from, setFrom] = useState("");
  const [slotID, setSlotID] = useState("");
  const [revision, setRevision] = useState(0);
  const [moving, setMoving] = useState(false);
  const [cancelling, setCancelling] = useState(false);
  const [busy, setBusy] = useState(false);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const confirmedHeading = useRef<HTMLHeadingElement>(null);
  const justBooked = useRef(false);
  const path = managerPath ?? `/estimates/${token}/visit`;
  const repeat = repeatTotal !== undefined;

  useEffect(() => {
    let active = true;
    const params = new URLSearchParams();
    if (from) params.set("from", from);
    if (moving) params.set("move", "1");
    api<VisitView>(`${path}?${params}`).then((result) => {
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
  }, [path, from, revision, moving]);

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

  function changeMoving(active: boolean) {
    setError("");
    setNotice("");
    setSlotID("");
    setLoading(true);
    setMoving(active);
  }

  async function book(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!view || !slotID || busy || loading) return;
    setBusy(true);
    setError("");
    setNotice("");
    try {
      const booking = await api<VisitBooking>(path, "POST", {
        action: view.booking ? "move" : "book", slotId: slotID, bookingId: view.booking?.id, total: repeatTotal,
      });
      justBooked.current = true;
      setView({ ...view, booking, recheck: false, reason: undefined });
      setMoving(false);
      setCancelling(false);
      onChange?.();
    } catch (failure) {
      setError(message(failure));
      refresh(from, false);
    } finally { setBusy(false); }
  }

  async function cancel() {
    if (!view?.booking || busy) return;
    setBusy(true);
    setError("");
    try {
      await api(path, "POST", { action: "cancel", bookingId: view.booking.id });
      setView({ ...view, booking: undefined, recheck: false, reason: undefined });
      setMoving(false);
      setCancelling(false);
      setNotice("Выезд отменён. Время снова свободно.");
      refresh();
      onChange?.();
    } catch (failure) {
      setError(message(failure));
      refresh(from, false);
    } finally { setBusy(false); }
  }

  async function handoff() {
    if (busy) return;
    setBusy(true);
    setError("");
    try {
      const result = await api<{ reason: string }>(path, "POST", { action: "handoff" });
      setView((current) => current && { ...current, reason: result.reason });
      setNotice("Менеджер получил задачу и свяжется с вами.");
      onChange?.();
    } catch (failure) { setError(message(failure)); }
    finally { setBusy(false); }
  }

  const timeZone = view?.timeZone ?? "Europe/Moscow";
  const days = [...new Set(view?.slots?.map((slot) => businessDay(slot.start, timeZone)))];
  const slots = view?.slots?.filter((slot) => businessDay(slot.start, timeZone) === day) ?? [];
  const choice = slots.find((slot) => slot.id === slotID);
  const booking = view?.booking;
  const future = !!booking && Date.parse(booking.slot.start) > Date.now();
  const choosing = !booking || (future && !view?.moveBlocked && (moving || view?.recheck));
  const pending = loading || busy;
  const bookLabel = booking ? "Подтвердить новое время" : "Забронировать выезд";

  return <section className="visit-panel" aria-label="Запись на выезд">
    {view && pending && <UpdateIndicator>{busy ? "Обновляем запись…" : "Проверяем свободное время в CRM…"}</UpdateIndicator>}
    {booking && <div className="visit-confirmed notice positive" role="status">
      <span className="visit-success-mark" aria-hidden="true">✓</span>
      <h3 ref={confirmedHeading} tabIndex={-1}>{view?.recheck ? "Предыдущее время выезда" : "Выезд забронирован"}</h3>
      <p>{visitDates(booking, timeZone)} · {booking.slot.crew}</p>
    </div>}
    {view?.recheck && <p className="visit-explanation">Смета или адрес изменились. Старое время сохраняется, пока вы выбираете новое.</p>}
    <Alert text={error} />
    {notice && <p className="visit-explanation" role="status">{notice}</p>}
    {future && <div className="controls visit-manage">
      {!view?.recheck && !view?.moveBlocked && <Button disabled={pending || cancelling} onClick={() => changeMoving(!moving)}>{moving ? "Оставить прежнее время" : "Перенести выезд"}</Button>}
      {!cancelling && <Button kind="text" disabled={pending} onClick={() => setCancelling(true)}>Отменить выезд</Button>}
      {cancelling && <div className="visit-cancel">
        <p>Отменить запись и освободить время бригады?</p>
        <Button disabled={pending} onClick={() => void cancel()}>Подтвердить отмену</Button>
        <Button kind="text" onClick={() => setCancelling(false)}>Оставить запись</Button>
      </div>}
    </div>}
    {choosing && !cancelling && <div className="visit-options">
      <h3>{booking ? "Выберите новое время" : "Выберите время выезда"}</h3>
      {!!view?.durationMinutes && <p className="visit-duration">
        Работы займут около <strong>{durationLabel(view.durationMinutes)}</strong>. Время в пути учтено в расписании бригады.
      </p>}
      {loading && !view && <p className="muted motion-pending" role="status">Проверяем свободное время в CRM…</p>}
      {view && !view.enabled && <p className="notice">Время визита согласует менеджер.</p>}
      {view?.unsupported && <p className="notice">Для этого объёма работ бригаду подберёт менеджер.</p>}
      {view?.enabled && !view.unsupported && view.range && <>
        <label className="label visit-date">
          <span>Искать с даты</span>
          <input type="date" min={view.today} max={view.lastDay} value={(loading && from) || view.range.from} disabled={pending}
            onChange={(event) => { if (event.target.value) refresh(event.target.value); }} />
        </label>
        {!days.length ? <p className="muted">На эти даты нет свободных окон. Попробуйте выбрать другой день.</p>
          : <form onSubmit={book} aria-busy={pending}>
            <div className="visit-days" role="group" aria-label="Дни со свободным временем">
              {days.map((date) => <button key={date} type="button" className={`choice ${date === day ? "active" : ""}`}
                aria-pressed={date === day} disabled={pending} onClick={() => { setDay(date); setSlotID(""); }}>{calendarDate(date, true)}</button>)}
            </div>
            <fieldset className="visit-slots">
              <legend className="visually-hidden">Свободное время</legend>
              {slots.map((slot) => <label className="visit-slot" key={slot.id}>
                <input type="radio" name="visit-slot" value={slot.id} checked={slotID === slot.id} disabled={pending}
                  onChange={() => setSlotID(slot.id)} />
                <span><strong>{visitHours(slot.start, slot.end, timeZone)}</strong> <small>{slot.crew}</small></span>
              </label>)}
            </fieldset>
            {managerPath
              ? <div className="controls"><Button type="submit" kind="primary" disabled={!choice || pending}>{bookLabel}</Button></div>
              : <CustomerAction label={bookLabel} caption={choice ? calendarDate(day, true) : "Запись на выезд"}
                detail={choice ? visitHours(choice.start, choice.end, timeZone) : "Выберите время"} disabled={!choice || pending} />}
          </form>}
      </>}
      <div className="controls">
        {error && !loading && <Button onClick={() => refresh()}>Обновить время</Button>}
        {!managerPath && !notice && (!days.length || view?.recheck) && !loading &&
          <Button kind="text" disabled={busy} onClick={() => void handoff()}>Попросить подобрать время</Button>}
      </div>
    </div>}
  </section>;
}
