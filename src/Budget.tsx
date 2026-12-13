import { money, type BudgetPlan, type Estimate, type Option, type OrderIntent } from "./api";

export const emptyIntent: OrderIntent = { budget: 0, windows: 0, requiredWindows: 0 };
export const budgetExample = "Здравствуйте! Нужна уборка после ремонта, квартира 70 квадратов. Ещё четыре окна, два из них можем оставить на потом. Можно уложиться в 15 тысяч?";
export const defaultWindowRate = 85000;
export const maxOrderRubles = 1030000000;

export function BudgetFields({ intent, onChange }: { intent: OrderIntent; onChange: (intent: OrderIntent) => void }) {
  return <div className="input-grid">
    <label className="label"><span>Бюджет, ₽</span>
      <input type="number" min={0} max={maxOrderRubles} step="0.01" value={intent.budget ? intent.budget / 100 : ""}
        placeholder="Можно оставить пустым"
        onChange={(event) => onChange({ ...intent, budget: Math.round(Number(event.target.value) * 100) })} />
    </label>
    <label className="label"><span>Окон всего</span>
      <input type="number" min={0} max={30} step={1} value={intent.windows} onChange={(event) => {
        const windows = Number(event.target.value);
        const requiredWindows = intent.requiredWindows === intent.windows ? windows : Math.min(windows, intent.requiredWindows);
        onChange({ ...intent, windows, requiredWindows });
      }} />
    </label>
    <label className="label"><span>Окон обязательно сейчас</span>
      <input type="number" min={0} max={intent.windows} step={1} value={intent.requiredWindows}
        onChange={(event) => onChange({ ...intent, requiredWindows: Number(event.target.value) })} />
    </label>
  </div>;
}

export function EstimateLines({ estimate }: { estimate: Estimate }) {
  return <dl className="order-lines">
    <div><dt>Уборка · {estimate.service}, {estimate.area} м²</dt><dd>{money(estimate.base)}</dd></div>
    {estimate.windows > 0 && <div><dt>Мойка окон · {estimate.windows} шт. × {money(estimate.rate)}</dt><dd>{money(estimate.windows * estimate.rate)}</dd></div>}
    {!estimate.extras?.length && estimate.oven && <div><dt>Мытьё духовки изнутри · {estimate.oven.count} шт. × {money(estimate.oven.rate)}</dt>
      <dd>{money(estimate.oven.count * estimate.oven.rate)}</dd></div>}
    {estimate.extras?.map((extra) => <div key={extra.code ?? "oven_inside"}>
      <dt>{extra.label || "Мытьё духовки изнутри"}{extra.unit !== "за работу" && ` · ${extra.count} ${extra.unit || "шт."} × ${money(extra.rate)}`}</dt>
      <dd>{money(extra.count * extra.rate)}</dd>
    </div>)}
    <div className="order-total"><dt>Итого</dt><dd>{money(estimate.total)}</dd></div>
  </dl>;
}

export function BudgetOptions({ plan, intent, choice, onChoose }: {
  plan: BudgetPlan; intent: OrderIntent; choice: Option | ""; onChoose: (choice: Option) => void;
}) {
  if (!plan.full) return <p className="notice">Для сметы нужны вид уборки, площадь и ставка в прайсе.</p>;
  return <div className="order-stack">
    <div className="quote">
      <strong>Полный заказ · {money(plan.full.total)}</strong>
      <EstimateLines estimate={plan.full} />
      {plan.overBy > 0 ? <p>Выше бюджета на {money(plan.overBy)}.</p> :
        <label className="order-check"><input type="radio" name="budget-option" checked={choice === "full"} onChange={() => onChoose("full")} /> Выбрать полный заказ</label>}
    </div>
    {plan.fit && <div className="quote">
      <strong>В рамках бюджета · {money(plan.fit.total)}</strong>
      <EstimateLines estimate={plan.fit} />
      <p>Отложим окна · {intent.windows - plan.fit.windows} шт.</p>
      <label className="order-check"><input type="radio" name="budget-option" checked={choice === "fit"} onChange={() => onChoose("fit")} /> Выбрать вариант в бюджете</label>
    </div>}
    {plan.overBy > 0 && !plan.fit &&
      <p className="notice">Обязательные работы выходят за бюджет. Можно передать заявку менеджеру с этим условием.</p>}
  </div>;
}
