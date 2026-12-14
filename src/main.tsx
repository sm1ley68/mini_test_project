import { StrictMode, useCallback, useEffect, useState } from "react";
import { createRoot } from "react-dom/client";
import { api, message, type Service, type Services } from "./api";
import { Alert, Button } from "./components";
import { Client } from "./Client";
import { AgentIntake } from "./AgentIntake";
import { Login, Manager } from "./Manager";
import { EstimatePage } from "./EstimatePage";
import { Settings } from "./Settings";
import { Calendar } from "./Calendar";
import { Automation } from "./Automation";
import "@fontsource-variable/golos-text";
import "./style.css";
import "./workspace.css";
import "./motion.css";

const path = window.location.pathname.replace(/\/$/, "") || "/";
const isManager = path === "/manager";
const isSettings = path === "/settings";
const isSchedule = path === "/schedule";
const isAutomation = path === "/automation";
const isStaff = isManager || isSettings || isSchedule || isAutomation;
const useForm = new URLSearchParams(location.search).get("form") === "1";
const estimateToken = path.startsWith("/estimate/") ? path.split("/")[2] : "";

function App() {
  const [catalog, setCatalog] = useState<Services>();
  const [authenticated, setAuthenticated] = useState<boolean>();
  const [demoAccess, setDemoAccess] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [revision, setRevision] = useState(0);
  const onLogout = useCallback(() => setAuthenticated(false), []);

  useEffect(() => {
    if (estimateToken || isManager || isSchedule || isAutomation || (isSettings && !authenticated)) return;
    let alive = true;
    api<Services>("/services").then((response) => {
      if (alive) { setCatalog(response); setError(""); }
    }).catch((reason) => { if (alive) setError(message(reason)); });
    return () => { alive = false; };
  }, [authenticated, revision]);

  useEffect(() => {
    if (!isStaff) return;
    let alive = true;
    api<{ authenticated: boolean; demoAccess: boolean }>("/session").then((response) => {
      if (alive) { setAuthenticated(response.authenticated); setDemoAccess(response.demoAccess); setError(""); }
    }).catch((reason) => { if (alive) setError(message(reason)); });
    return () => { alive = false; };
  }, [revision]);

  function updateService(service: Service) {
    setCatalog((old) => old && { ...old, services: old.services.map((item) => item.id === service.id ? service : item) });
    setNotice("Настройки сохранены.");
  }

  async function logout() {
    try {
      await api("/session", "DELETE");
      setNotice("");
      onLogout();
    } catch (reason) {
      setError(message(reason));
    }
  }

  const service = catalog?.services.find((item) => path === `/request/${item.id}`) ?? (path === "/" ? catalog?.services[0] : undefined);
  return <>
    <a className="skip" href="#main">К содержанию</a>
    <header className={isManager && authenticated ? "top top-workspace" : "top"}><div className="top-inner">
      <a href="/" className="brand"><span className="brand-icon" aria-hidden="true"><i /><i /><i /></span>Входящие</a>
      <nav className="nav" aria-label="Разделы">
        {isStaff && <a className="tab" href="/manager" aria-current={isManager ? "page" : undefined}>Очередь</a>}
        {isStaff && authenticated && <a className="tab" href="/schedule" aria-current={isSchedule ? "page" : undefined}>Расписание</a>}
        {isStaff && authenticated && <a className="tab" href="/automation" aria-current={isAutomation ? "page" : undefined}>Автоматизация</a>}
        {isStaff && authenticated && <a className="tab" href="/settings" aria-current={isSettings ? "page" : undefined}>Настройки</a>}
        {isStaff && authenticated && !demoAccess && <button className="tab" type="button" onClick={() => void logout()}>Выйти</button>}
        {!isStaff && <a className="tab" href="/manager">Кабинет менеджера</a>}
      </nav>
    </div></header>
    <main id="main" className={isManager && authenticated ? "shell shell-workspace" : "shell"}>
      <Alert text={error} />
      {error && <Button onClick={() => setRevision((value) => value + 1)}>Повторить загрузку</Button>}
      {notice && authenticated && <p className="notice positive" role="status">{notice}</p>}
      {estimateToken ? <EstimatePage token={estimateToken} /> : isStaff ? <>
        {authenticated === undefined && !error && <p className="empty">Загружаем кабинет…</p>}
        {authenticated === false && <Login onLogin={() => setAuthenticated(true)} />}
        {authenticated && isManager && <Manager onLogout={onLogout} />}
        {authenticated && isSchedule && <Calendar />}
        {authenticated && isAutomation && <Automation />}
        {authenticated && isSettings && catalog && <Settings services={catalog.services}
          onSave={updateService} onLogout={onLogout} onReload={() => setRevision((value) => value + 1)} />}
      </> : <>
        {!catalog && !error && <p className="empty">Загружаем услуги…</p>}
        {catalog && service && (!useForm
          ? <AgentIntake key={service.id} service={service} />
          : <Client key={service.id} service={service} services={catalog.services} />)}
        {catalog && !service && <div className="panel pad"><h1>Услуга не найдена</h1><a href="/">К списку услуг</a></div>}
      </>}
      <footer>{isStaff ? <a href="/">Страница клиента</a> : <span>«Входящие» · приём заявок на услуги</span>}</footer>
    </main>
  </>;
}

createRoot(document.getElementById("root")!).render(<StrictMode><App /></StrictMode>);
