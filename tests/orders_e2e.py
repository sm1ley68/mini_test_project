"""Browser and API acceptance checks against a disposable running PostgreSQL-backed app."""

import os
import re
from datetime import date, timedelta
from pathlib import Path
from uuid import uuid4

from playwright.sync_api import expect, sync_playwright


base = os.environ.get("TEST_BASE_URL", "http://127.0.0.1:8766")
password = os.environ.get("TEST_MANAGER_PASSWORD", "vhodjashie-demo")
screenshot_dir = os.environ.get("TEST_SCREENSHOT_DIR")
label = os.environ.get("TEST_ORDER_LABEL", uuid4().hex[:6])
leave_mismatch = os.environ.get("TEST_LEAVE_MISMATCH") == "1"
headers = {"X-Intake-Request": "1"}
intent = {"budget": 1_500_000, "windows": 4, "requiredWindows": 2}
old_assignment = {"kind": "renovation", "area": "70", "windows": 4, "total": 1_600_000, "invoice": 1_600_000}
budget_text = "Уборка после ремонта, квартира 70 м² и четыре окна. Бюджет до 15 000 ₽. Два окна можем оставить на потом."


def capture(locator, name):
    if screenshot_dir:
        target = Path(screenshot_dir)
        target.mkdir(parents=True, exist_ok=True)
        locator.screenshot(path=str(target / name))


def get(context, path):
    result = context.request.get(path)
    assert result.ok, (result.status, result.text())
    return result.json()


def post(context, path, **data):
    result = context.request.post(path, headers=headers, data=data)
    assert result.ok, (result.status, result.text())
    return result.json()


def patch_order(staff, lead, action, **data):
    return post(staff, f"/api/manager/leads/{lead['id']}/order", action=action, version=lead["version"], **data)


def token(lead):
    return lead["order"]["offer"]["token"]


def confirm(context, lead, reminder=""):
    return post(context, f"/api/estimates/{token(lead)}/confirmation", reminder=reminder)


def fixture(customer, staff, name, visit):
    draft = post(customer, "/api/services/cleaning/analysis", text=budget_text)
    post(customer, "/api/leads", analysisId=draft["id"], intent=intent, selection="fit",
         customer=name, contact="fixture@example.test",
         values={"date": visit, "address": "Лесная, 19"})
    return get(staff, f"/api/manager/leads/{draft['id']}")


def select(clerk, name):
    clerk.get_by_role("button", name=re.compile(re.escape(name))).first.click()
    return clerk.get_by_role("region", name="Смета и сверка")


with sync_playwright() as driver:
    browser = driver.chromium.launch(headless=True, channel=os.environ.get("TEST_BROWSER_CHANNEL"))
    customer = browser.new_context(base_url=base, viewport={"width": 1350, "height": 1000})
    staff = browser.new_context(base_url=base, viewport={"width": 1350, "height": 1000})
    today = get(customer, "/api/services")["today"]
    visit = (date.fromisoformat(today) + timedelta(days=2)).isoformat()

    form = customer.new_page()
    form.goto("/request/cleaning?form=1")
    form.get_by_role("button", name="Пример с бюджетом").click()
    form.get_by_role("button", name="Разобрать запрос").click()
    options = form.get_by_role("region", name="Смета под бюджет")
    expect(options.get_by_label("Окон всего")).to_have_value("4")
    expect(options.get_by_label("Окон обязательно сейчас")).to_have_value("2")
    options.get_by_label("Окон обязательно сейчас").fill("4")
    options.get_by_role("button", name="Рассчитать варианты").click()
    expect(options.get_by_text("Обязательные работы выходят за бюджет.", exact=False)).to_be_visible()
    expect(options.get_by_role("radio", name="Выбрать вариант в бюджете")).to_have_count(0)
    options.get_by_label("Окон обязательно сейчас").fill("2")
    options.get_by_role("button", name="Рассчитать варианты").click()
    expect(options.get_by_text(re.compile(r"В рамках бюджета · 14\s300"))).to_be_visible()
    options.get_by_role("radio", name="Выбрать вариант в бюджете").check()
    capture(options, "orders-budget.png")
    form.get_by_label("Дата визита").fill(visit)
    form.get_by_label("Адрес").fill("Лесная, 19")
    main_name = f"Мария · {label}"
    form.get_by_label("Как к вам обращаться").fill(main_name)
    form.get_by_label("Телефон или почта").fill("maria@example.test")
    form.get_by_role("button", name="Передать менеджеру").click()
    expect(form.get_by_role("heading", name=re.compile("Заявка .* передана"))).to_be_visible()

    clerk = staff.new_page()
    clerk.goto("/manager")
    clerk.get_by_label("Пароль").fill(password)
    clerk.get_by_role("button", name="Войти").click()
    work = select(clerk, main_name)
    desk = clerk.get_by_role("complementary", name="Панель заказа")
    desk.get_by_role("button", name="Подготовить смету").click()
    work.get_by_role("button", name="Рассчитать смету").click()
    work.get_by_role("button", name="Создать ссылку на смету в бюджете").click()
    link = work.get_by_role("link", name="Открыть смету клиента").get_attribute("href")

    work.get_by_role("button", name="Указать переданное задание").click()
    work.get_by_label("Окон в задании").fill("4")
    work.get_by_label("Сумма в задании, ₽").fill("16000")
    work.get_by_label("Сумма счёта, ₽").fill("16000")
    work.get_by_role("button", name="Сохранить задание").click()
    expect(work.get_by_text("Клиент ещё не подтвердил смету.")).to_be_visible()

    approval = customer.new_page()
    approval.goto(link)
    expect(approval.get_by_role("heading", name="Смета на уборку")).to_be_visible()
    approval.get_by_role("checkbox", name="Напомнить про оставшиеся окна").check()
    approval.get_by_label("Дата напоминания").fill(today)
    capture(approval.locator(".estimate-page"), "orders-approval.png")
    approval.get_by_role("button", name="Подтвердить смету").click()
    expect(approval.get_by_role("heading", name="Смета подтверждена")).to_be_visible()

    later = fixture(customer, staff, f"Игорь · {label}", visit)
    later = patch_order(staff, later, "publish_estimate", intent=intent, choice="fit")
    first = token(later)
    confirm(customer, later)
    later = get(staff, f"/api/manager/leads/{later['id']}")
    later = patch_order(staff, later, "record_assignment", assignment=old_assignment)
    assert later["orderCheck"]["status"] == "mismatch"
    later = patch_order(staff, later, "publish_estimate", intent=intent, choice="full")
    assert later["orderCheck"]["revision"] == 1
    assert customer.request.get(f"/api/estimates/{first}").status == 404
    confirm(customer, later)
    confirm(customer, later)
    later = get(staff, f"/api/manager/leads/{later['id']}")
    assert later["orderCheck"]["status"] == "match" and later["orderCheck"]["revision"] == 2
    assert len(later["order"]["confirmations"]) == 2

    waiting = fixture(customer, staff, f"Ольга · {label}", visit)
    waiting = patch_order(staff, waiting, "publish_estimate", intent=intent, choice="fit")
    waiting = patch_order(staff, waiting, "record_assignment", assignment=old_assignment)
    assert waiting["orderCheck"]["status"] == "review"

    clerk.get_by_role("button", name="Проверить заказы перед выездом").click()
    audit = clerk.get_by_role("region", name="Сверка открытых заказов")
    for name, state in ((main_name, "Есть расхождение"), (f"Игорь · {label}", "Совпадает"), (f"Ольга · {label}", "Ручная проверка")):
        expect(audit.get_by_role("listitem").filter(has_text=name).get_by_text(state)).to_be_visible()
    capture(audit, "orders-audit.png")

    work = select(clerk, main_name)
    expect(work.get_by_text("Разница по окнам · +2 шт.")).to_be_visible()
    expect(work.get_by_text(re.compile(r"Разница по заданию · \+1\s700"))).to_be_visible()
    capture(clerk.locator("#dispatch"), "orders-dispatch.png")
    work.get_by_role("button", name="Подготовить повторное предложение").click()
    expect(work.get_by_text(re.compile(r"итого.*1\s700|= 1\s700"))).to_be_visible()
    deferred = work.locator(".order-sub").filter(has=clerk.get_by_role("heading", name="Отложенные работы"))
    capture(deferred, "orders-repeat.png")
    work.get_by_label("Согласованная дата повторного визита").fill(visit)
    work.get_by_role("button", name="Зафиксировать повторную запись").click()
    expect(work.get_by_text("Повторная запись отмечена.")).to_be_visible()

    desk.get_by_role("button", name="Обновить задание по смете").click()
    expect(work.get_by_text(re.compile(r"Разница по счёту · \+1\s700"))).to_be_visible()
    expect(work.get_by_text("Разница по окнам · +2 шт.")).to_have_count(0)
    desk.get_by_role("button", name="Сверить сумму счёта").click()
    expect(work.get_by_label("Сумма счёта, ₽")).to_be_focused()
    work.get_by_label("Сумма счёта, ₽").fill("14300")
    work.get_by_role("button", name="Сохранить задание").click()
    expect(work.get_by_text("Совпадает", exact=True)).to_be_visible()
    if leave_mismatch:
        work.get_by_role("button", name="Указать переданное задание").click()
        work.get_by_label("Окон в задании").fill("4")
        work.get_by_label("Сумма в задании, ₽").fill("16000")
        work.get_by_label("Сумма счёта, ₽").fill("16000")
        work.get_by_role("button", name="Сохранить задание").click()
        expect(work.get_by_text("Разница по окнам · +2 шт.")).to_be_visible()

    assert customer.request.get("/api/manager/order-audit").status == 401
    browser.close()

print("Passed: budget constraints, separate confirmation, three audit outcomes, consent and repeat booking, invoice handling")
