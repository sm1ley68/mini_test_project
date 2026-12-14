import { useEffect, useState, type FormEvent } from "react";
import { api, leadNumber, message, money, type EstimateView } from "./api";
import { EstimateLines } from "./Budget";
import { Alert, CustomerAction } from "./components";
import { SmoothRegion, UpdateIndicator } from "./motion";
import { VisitPicker } from "./VisitBooking";

function twoWeeksAfter(value: string) {
  const date = new Date(value + "T12:00:00Z");
  date.setUTCDate(date.getUTCDate() + 14);
  return date.toISOString().slice(0, 10);
}

export function EstimatePage({ token }: { token: string }) {
  const [offer, setOffer] = useState<EstimateView>();
  const [error, setError] = useState("");
  const [consent, setConsent] = useState(false);
  const [reminder, setReminder] = useState("");
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    let active = true;
    api<EstimateView>(`/estimates/${token}`).then((result) => {
      if (active) {
        setOffer(result);
        setReminder(twoWeeksAfter(result.today));
      }
    }).catch((failure) => { if (active) setError(message(failure)); });
    return () => { active = false; };
  }, [token]);

  async function confirm(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setBusy(true);
    setError("");
    try {
      setOffer(await api<EstimateView>(`/estimates/${token}/confirmation`, "POST", { reminder: consent ? reminder : "" }));
    } catch (reason) {
      setError(message(reason));
    } finally {
      setBusy(false);
    }
  }

  return <div className="estimate-page panel pad">
    {busy && <UpdateIndicator>Подтверждаем смету…</UpdateIndicator>}
    <SmoothRegion>
      <Alert text={error} />
      {!offer && !error && <p className="empty">Загружаем смету…</p>}
      {offer && <>
        <p className="context">Заявка {leadNumber(offer.number)} · версия {offer.revision}</p>
        <h1>{offer.state === "confirmed" ? "Смета подтверждена" : "Смета на уборку"}</h1>
        <EstimateLines estimate={offer.estimate} />
        {offer.budget > 0 && offer.estimate.total > offer.budget &&
          <p className="notice">Смета выше указанного бюджета на {money(offer.estimate.total - offer.budget)}.</p>}
        {offer.remaining > 0 && <p className="notice">Отложенные работы · мойка окон, {offer.remaining} шт.</p>}
        {!!offer.deferredOvens && <p className="notice">Отложенные работы · мытьё духовки, {offer.deferredOvens} шт.</p>}
        {offer.deferredExtras?.filter((extra) => extra.code !== "oven_inside").map((extra) =>
          <p className="notice" key={extra.code}>Отложенные работы · {extra.label} · {extra.count} {extra.unit}</p>)}
        {offer.state === "pending" && <form onSubmit={confirm}>
          {(offer.remaining > 0 || !!offer.deferredOvens || !!offer.deferredExtras?.length) && <>
            <label className="order-check"><input type="checkbox" checked={consent} onChange={(event) => setConsent(event.target.checked)} />
              {offer.remaining > 0 && !offer.deferredOvens && !offer.deferredExtras?.length ? "Напомнить про оставшиеся окна" : "Напомнить про отложенные работы"}</label>
            {consent && <label className="label order-date"><span>Дата напоминания</span>
              <input type="date" min={offer.today} required value={reminder} onChange={(event) => setReminder(event.target.value)} />
            </label>}
          </>}
          <p className="muted order-copy">Подтвердите состав и цену.</p>
          <CustomerAction label="Подтвердить смету" caption="Сумма сметы" detail={money(offer.estimate.total)} disabled={busy} />
        </form>}
        {offer.state === "confirmed" && <>
          {offer.repeatDate ? <p className="notice positive">Повторный выезд · {offer.repeatDate.split("-").reverse().join(".")}</p>
            : offer.reminder && <p className="notice">Дата напоминания — {offer.reminder.split("-").reverse().join(".")}.</p>}
          <VisitPicker key={token} token={token} />
        </>}
        {offer.state === "expired" && <p className="notice">Эта ссылка больше не принимает подтверждения. Запросите актуальную смету.</p>}
      </>}
    </SmoothRegion>
  </div>;
}
