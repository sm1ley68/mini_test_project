import { useState, type FormEvent } from "react";
import { api, ApiError, message, type Service } from "./api";
import { defaultWindowRate } from "./Budget";
import { Alert, Button } from "./components";
import { SmoothRegion } from "./motion";

export function Settings({
  services, onSave, onLogout, onReload,
}: {
  services: Service[]; onSave: (service: Service) => void; onLogout: () => void; onReload: () => void;
}) {
  const [selected, setSelected] = useState(services[0]?.id);
  const service = services.find((item) => item.id === selected);
  return <>
    <header className="page-head"><div><p className="context">Кабинет менеджера</p>
      <h1>Настройки услуг</h1><p>Обязательные поля и прайс для новых заявок.</p></div>
      <div className="service-switch" aria-label="Услуги">
        {services.map((item) => <button type="button" key={item.id} className={item.id === selected ? "choice active" : "choice"}
          aria-pressed={item.id === selected} onClick={() => setSelected(item.id)}>{item.id === "cleaning" ? "Клининг" : "Ремонт техники"}</button>)}
      </div>
    </header>
    <SmoothRegion>
      {service && <ServiceForm key={service.id + ":" + service.version} service={service}
        onSave={onSave} onLogout={onLogout} onReload={onReload} />}
    </SmoothRegion>
  </>;
}

function ServiceForm({ service, onSave, onLogout, onReload }: {
  service: Service; onSave: (service: Service) => void; onLogout: () => void; onReload: () => void;
}) {
  const [error, setError] = useState("");
  const [copied, setCopied] = useState("");
  const [busy, setBusy] = useState(false);
  const [stale, setStale] = useState(false);
  const link = new URL(`/request/${service.id}`, location.origin).href;
  const options = service.fields.find((field) => field.key === "kind")?.options ?? {};

  async function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const data = new FormData(event.currentTarget);
    setError("");
    setBusy(true);
    try {
      const updated = await api<Service>(`/manager/services/${service.id}`, "PUT", {
        version: service.version, name: data.get("name"), required: data.getAll("required"),
        windowRate: service.id === "cleaning" ? Math.round(Number(data.get("windowRate")) * 100) : undefined,
        rates: Object.fromEntries(Object.keys(service.rates).map((key) => [key, Math.round(Number(data.get(key)) * 100)])),
      });
      onSave(updated);
    } catch (reason) {
      setError(message(reason));
      if (reason instanceof ApiError && reason.status === 401) onLogout();
      if (reason instanceof ApiError && reason.status === 409) setStale(true);
    } finally {
      setBusy(false);
    }
  }

  async function copyLink() {
    try {
      await navigator.clipboard.writeText(link);
      setCopied("Ссылка скопирована.");
    } catch {
      setCopied("Выделите ссылку для копирования.");
    }
  }

  return <div className="client-grid motion-result">
    <section className="panel pad"><h2>Параметры и прайс</h2><Alert text={error} />
      <form onSubmit={save}>
        <label className="label"><span>Название услуги</span>
          <input name="name" required minLength={2} maxLength={80} defaultValue={service.name} />
        </label>
        <fieldset><legend>Обязательные параметры</legend>
          {service.fields.map((field) => <label className="rule" key={field.key}>
            <span>{field.label}</span><input type="checkbox" name="required" value={field.key} defaultChecked={field.required} />
          </label>)}
        </fieldset>
        {service.policy === "area" && <fieldset><legend>Прайс, ₽ за м²</legend>
          <div className="input-grid">{Object.entries(service.rates).map(([key, value]) => <label className="label" key={key}>
            <span>{options[key]}</span><input type="number" step="0.01" min={0} max={1000000}
              name={key} required defaultValue={value / 100} /></label>)}
            <label className="label"><span>Мойка одного окна, ₽</span>
              <input name="windowRate" type="number" min="0.01" max="1000000" step="0.01" required
                defaultValue={(service.windowRate ?? defaultWindowRate) / 100} />
            </label>
          </div><p className="muted side-note">Ставка 0 скрывает предварительную стоимость для этого вида уборки.</p>
        </fieldset>}
        {service.policy === "diagnosis" && <p className="notice">Стоимость мастер сообщает после диагностики.</p>}
        <div className="controls"><Button type="submit" kind="primary" disabled={busy || stale}>Сохранить настройки</Button>
          {stale && <Button onClick={onReload}>Обновить настройки</Button>}</div>
      </form>
    </section>
    <aside className="panel pad client-side">
      <h2>Ссылка для клиентов</h2>
      <p>Эта ссылка открывает форму выбранной услуги.</p>
      <label className="label"><span className="visually-hidden">Ссылка на услугу</span>
        <input readOnly value={link} onFocus={(event) => event.target.select()} /></label>
      <div className="controls"><Button onClick={() => void copyLink()}>Скопировать ссылку</Button>
        <a className="button text" href={link}>Открыть</a></div>
      {copied && <p className="side-note" role="status">{copied}</p>}
      <p className="side-note">Версия настроек {service.version}. Существующие заявки хранят свой прайс.</p>
    </aside>
  </div>;
}
