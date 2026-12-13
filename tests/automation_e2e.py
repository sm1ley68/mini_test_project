"""Verify historical replay, safe publication, and live pricing against a fresh demo DB."""

import os
from datetime import date, timedelta

from playwright.sync_api import expect, sync_playwright


BASE = os.environ.get("TEST_BASE_URL", "http://127.0.0.1:8766")
PASSWORD = os.environ.get("TEST_MANAGER_PASSWORD", "vhodjashie-demo")
HEADERS = {"X-Intake-Request": "1"}
ROOT = "/api/manager/automation"
OVEN = "Нужна уборка после ремонта, 70 м². Плюс помойте бытовую духовку изнутри."


def get(context, path):
    response = context.request.get(path)
    assert response.ok, (response.status, response.text())
    return response.json()


def post(context, path, **data):
    response = context.request.post(path, headers=HEADERS, data=data)
    assert response.ok, (response.status, response.text())
    return response.json()


def start(page, request):
    page.goto("/request/cleaning")
    page.get_by_label("Ваш запрос").fill(request)
    page.get_by_role("button", name="Отправить помощнику").click()


def answer(page, label, value):
    page.get_by_label(label).fill(value)
    page.get_by_role("button", name="Ответить").click()


def identify(page):
    page.get_by_label("Как к вам обращаться").fill("Тест духовки")
    page.get_by_label("Телефон или почта").fill("automation@example.test")
    page.get_by_role("button", name="Продолжить").click()


with sync_playwright() as driver:
    browser = driver.chromium.launch(channel=os.environ.get("TEST_BROWSER_CHANNEL"))
    staff = browser.new_context(base_url=BASE, viewport={"width": 1380, "height": 900})
    client = browser.new_context(base_url=BASE, viewport={"width": 375, "height": 850})
    assert client.request.get(ROOT).status == 401
    today = date.fromisoformat(get(client, "/api/services")["today"])
    owner = staff.new_page()
    owner.goto("/automation")
    owner.get_by_label("Пароль").fill(PASSWORD)
    owner.get_by_role("button", name="Войти").click()
    owner.get_by_role("button", name="Загрузить демо-примеры").click()
    expect(owner.get_by_role("button", name="Мытьё духовки изнутри 5")).to_be_visible()
    post(staff, ROOT + "/demo")
    assert get(staff, ROOT)["groups"][0]["count"] == 5

    examples = get(staff, ROOT + "/examples?category=missing_rate&code=oven_inside")
    old = next(example for example in examples if example["text"] == OVEN)
    edited = staff.request.patch(f"/api/manager/leads/{old['leadId']}", headers=HEADERS,
                                 data={"version": 1, "action": "edit", "values": {"area": "99"}})
    assert edited.ok, edited.text()
    owner.get_by_role("button", name="Сохранить черновик").click()
    owner.get_by_role("button", name="Проверить на прошлых заявках").click()
    expect(owner.get_by_text("Рассчитаем · 3", exact=True)).to_be_visible()
    expect(owner.get_by_text("Уточним · 1", exact=True)).to_be_visible()
    expect(owner.get_by_text("Менеджеру · 1", exact=True)).to_be_visible()
    report = get(staff, ROOT)["replay"]
    row = next(item for item in report["rows"] if item["example"]["text"] == OVEN)
    assert row["before"]["status"] == "manager" and row["after"]["total"] == 1_380_000, row
    control = [item for item in report["rows"] if item.get("control")]
    assert control[0]["before"] == control[0]["after"]
    assert control[1]["after"]["status"] == "manager"

    owner.get_by_label("Цена, ₽").fill("1250")
    owner.get_by_label("Если вариант неизвестен").select_option("manager")
    owner.get_by_role("button", name="Сохранить черновик").click()
    expect(owner.get_by_role("button", name="Включить правило")).to_have_count(0)
    stale = staff.request.post(ROOT + "/publish", headers=HEADERS,
                               data={"version": report["rule"], "replayId": report["id"]})
    assert stale.status == 409
    owner.get_by_role("button", name="Проверить на прошлых заявках").click()
    expect(owner.get_by_text("Менеджеру · 2", exact=True)).to_be_visible()
    owner.get_by_label("Цена, ₽").fill("1200")
    owner.get_by_label("Если вариант неизвестен").select_option("ask")
    owner.get_by_role("button", name="Сохранить черновик").click()
    owner.get_by_role("button", name="Проверить на прошлых заявках").click()
    expect(owner.get_by_role("button", name="Включить правило")).to_be_enabled()
    cleaning = next(item for item in get(staff, "/api/services")["services"] if item["id"] == "cleaning")
    tariff = staff.request.put("/api/manager/services/cleaning", headers=HEADERS, data={
        "version": cleaning["version"], "name": cleaning["name"], "rates": cleaning["rates"],
        "required": [field["key"] for field in cleaning["fields"] if field.get("required")],
    })
    assert tariff.ok, tariff.text()
    owner.get_by_role("button", name="Включить правило").click()
    expect(owner.get_by_text("Черновик или прайс изменились.", exact=False)).to_be_visible()
    owner.get_by_role("button", name="Проверить на прошлых заявках").click()
    owner.get_by_role("button", name="Включить правило").click()
    expect(owner.get_by_text("Правило включено для новых заявок.", exact=True)).to_be_visible()
    assert get(staff, ROOT)["active"]["rate"] == 120_000

    page = client.new_page()
    start(page, OVEN)
    answer(page, "Желаемая дата визита", (today + timedelta(days=2)).isoformat())
    answer(page, "Адрес уборки", "Лесная, 19")
    identify(page)
    expect(page.locator(".order-total").get_by_text("13 800 ₽", exact=True)).to_be_visible()
    expect(page.get_by_text("Мытьё духовки изнутри", exact=False)).to_be_visible()
    page.get_by_role("button", name="Подтвердить смету").click()
    expect(page.get_by_text("4 ч 15 мин", exact=True)).to_be_visible()
    assert page.evaluate("document.documentElement.scrollWidth <= window.innerWidth")
    page.get_by_role("button", name="Новая заявка").click()

    start(page, "Генеральная уборка 80 м². Ещё духовку изнутри.")
    expect(page.get_by_role("heading", name="Духовка бытовая или промышленная?")).to_be_visible()
    page.get_by_role("button", name="Промышленная").click()
    identify(page)
    expect(page.get_by_role("heading", name="Мойка промышленной духовки", exact=False)).to_be_visible()
    page.get_by_role("button", name="Передать менеджеру").click()
    expect(page.get_by_role("heading", name="Заявка передана менеджеру.", exact=False)).to_be_visible()
    groups = get(staff, ROOT)["groups"]
    assert any(group["code"] == "oven_industrial" and group["count"] == 1 for group in groups)
    for label, code, basis, price, minutes, alias in (
        ("Чистка дивана", "sofa_cleaning", "fixed", "2000", "45", "чистка дивана\nпочистить 2 дивана"),
        ("Мытьё холодильника изнутри", "fridge_inside", "unit", "800", "15", "холодильник изнутри\nхолодильника изнутри"),
    ):
        owner.get_by_role("button", name=f"{label} 2").click()
        expect(owner.get_by_role("heading", name=label, exact=True)).to_be_visible()
        owner.get_by_label("Название в смете").fill(label)
        owner.get_by_label("Способ расчёта").select_option(basis)
        owner.get_by_label("Цена, ₽").fill(price)
        owner.get_by_label("Длительность, мин").fill(minutes)
        owner.get_by_label("Фразы для распознавания", exact=False).fill(alias)
        owner.get_by_role("button", name="Сохранить черновик").click()
        owner.get_by_role("button", name="Проверить на прошлых заявках").click()
        owner.get_by_role("button", name="Включить правило").click()
        expect(owner.get_by_text("Правило включено для новых заявок.", exact=True)).to_be_visible()
        assert get(staff, ROOT + "?code=" + code)["active"]["basis"] == basis
    assert get(staff, ROOT)["active"]["rate"] == 120_000

    page.get_by_role("button", name="Новая заявка").click()
    start(page, "Генеральная уборка 70 м². Нужна чистка дивана. Помойте 2 холодильника изнутри.")
    answer(page, "Желаемая дата визита", (today + timedelta(days=2)).isoformat())
    answer(page, "Адрес уборки", "Лесная, 19")
    identify(page)
    expect(page.locator(".order-total").get_by_text("13 400 ₽", exact=True)).to_be_visible()
    expect(page.get_by_text("Чистка дивана", exact=True).last).to_be_visible()
    page.get_by_role("button", name="Подтвердить смету").click()
    expect(page.get_by_text("4 ч 15 мин", exact=True)).to_be_visible()
    order = get(staff, "/api/manager/leads")[0]["order"]
    assert order["assignment"]["extraCounts"] == {"sofa_cleaning": 1, "fridge_inside": 2}
    owner.set_viewport_size({"width": 375, "height": 850})
    assert owner.evaluate("document.documentElement.scrollWidth <= window.innerWidth")
    print("Three work rules, immutable replay, stale check, multi-work estimate and CRM duration: OK")
