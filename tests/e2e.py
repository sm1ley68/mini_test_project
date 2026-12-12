"""Browser acceptance check against a disposable running PostgreSQL-backed app."""

import os
import re
from datetime import date, timedelta
from pathlib import Path
from uuid import uuid4

from playwright.sync_api import expect, sync_playwright


base = os.environ.get("TEST_BASE_URL", "http://127.0.0.1:8766")
password = os.environ.get("TEST_MANAGER_PASSWORD", "vhodjashie-demo")
screenshot_dir = os.environ.get("TEST_SCREENSHOT_DIR")
channel = os.environ.get("TEST_BROWSER_CHANNEL")
suffix = uuid4().hex[:6]
tomorrow = (date.today() + timedelta(days=2)).isoformat()
mutation = {"X-Intake-Request": "1"}


def capture(page, name):
    if screenshot_dir:
        target = Path(screenshot_dir)
        target.mkdir(parents=True, exist_ok=True)
        page.screenshot(path=str(target / name), full_page=True)


with sync_playwright() as driver:
    browser = driver.chromium.launch(headless=True, channel=channel)
    customer = browser.new_context(base_url=base)
    staff = browser.new_context(base_url=base)
    errors = []
    clerk = staff.new_page()
    form = customer.new_page()
    for page in [form, clerk]:
        page.on("pageerror", lambda error: errors.append(str(error)))

    assert customer.request.get("/api/manager/leads").status == 401
    assert customer.request.post("/api/session", data={"password": password}).status == 403
    clerk.goto("/manager")
    clerk.get_by_label("Пароль").fill(password)
    clerk.get_by_role("button", name="Войти").click()
    expect(clerk.get_by_role("heading", name="Очередь заявок")).to_be_visible()

    form.goto("/request/cleaning?form=1")
    form.wait_for_load_state("networkidle")
    expect(form.get_by_role("heading", name="Уборка квартир")).to_be_visible()
    capture(form, "customer-start.png")
    form.get_by_role("button", name="Подставить пример").click()
    form.get_by_role("button", name="Разобрать запрос").click()
    expect(form.get_by_text(re.compile(r"12\s600\s₽"))).to_be_visible()
    expect(form.get_by_text("70 м²", exact=True)).to_be_visible()
    form.get_by_label("Дата визита").fill(tomorrow)
    form.get_by_label("Адрес").fill("Лесная, 19")
    form.get_by_label("Как к вам обращаться").fill(f"Мария {suffix}")
    form.get_by_label("Телефон или почта").fill("fixture-cleaning@example.test")
    form.get_by_role("button", name="Передать менеджеру").click()
    expect(form.get_by_role("heading", name=re.compile(r"Заявка № .* передана"))).to_be_visible()

    clerk.get_by_role("button", name=re.compile("Мария " + suffix)).click(timeout=10_000)
    detail = clerk.get_by_role("region", name="Выжимка заявки")
    expect(detail.get_by_text(re.compile(r"«70 м²».*«50 м²»"))).to_be_visible()
    expect(detail.get_by_text(re.compile(r"12\s600\s₽"))).to_be_visible()
    expect(detail.get_by_text("Уточнил клиент", exact=True)).to_have_count(2)
    capture(clerk, "manager-ready.png")
    detail.get_by_role("button", name="Взять в работу").click()
    expect(detail.get_by_text("В работе", exact=True)).to_be_visible()
    detail.get_by_text("История заявки").click()
    expect(detail.get_by_text("Взята в работу", exact=True)).to_be_visible()

    form.goto("/request/repair?form=1")
    form.get_by_label("Ваш запрос").fill("Нужно починить телевизор.")
    form.get_by_role("button", name="Разобрать запрос").click()
    expect(form.get_by_label("Марка и модель")).to_be_visible()
    expect(form.get_by_label("Что случилось")).to_be_visible()
    form.get_by_label("Как к вам обращаться").fill(f"Денис {suffix}")
    form.get_by_label("Телефон или почта").fill("fixture-repair@example.test")
    form.get_by_role("button", name="Передать на уточнение").click()
    expect(form.get_by_role("heading", name=re.compile(r"Заявка № .* передана"))).to_be_visible()

    clerk.get_by_role("button", name=re.compile("Денис " + suffix)).click(timeout=10_000)
    expect(detail.get_by_text("Цена после диагностики")).to_be_visible()
    expect(detail.get_by_role("button", name="Взять в работу")).to_have_count(0)
    detail.get_by_role("button", name="Отметить запрос уточнений").click()
    expect(detail.get_by_text("Ждёт ответа", exact=True)).to_be_visible()
    detail.get_by_role("button", name="Внести ответ клиента").click()
    detail.get_by_label("Марка и модель").fill("LG 42")
    detail.get_by_label("Что случилось").fill("Нет изображения")
    detail.get_by_role("button", name="Сохранить").click()
    expect(detail.get_by_text("Уточнил менеджер", exact=True)).to_have_count(2)
    detail.get_by_role("button", name="Взять в работу").click()
    expect(detail.get_by_text("В работе", exact=True)).to_be_visible()

    clerk.get_by_role("link", name="Настройки").click()
    expect(clerk.get_by_role("heading", name="Настройки услуг")).to_be_visible()
    expect(clerk.get_by_label("Ссылка на услугу")).to_have_value(base + "/request/cleaning")
    original_rate = clerk.get_by_label("После ремонта").input_value()
    try:
        clerk.get_by_label("После ремонта").fill("200")
        clerk.get_by_role("button", name="Сохранить настройки").click()
        expect(clerk.get_by_text("Настройки сохранены.")).to_be_visible()
        form.goto("/request/cleaning?form=1")
        form.get_by_role("button", name="Подставить пример").click()
        form.get_by_role("button", name="Разобрать запрос").click()
        expect(form.get_by_text(re.compile(r"14\s000\s₽"))).to_be_visible()

        clerk.get_by_role("link", name="Очередь").click()
        clerk.get_by_role("button", name=re.compile("Мария " + suffix)).click()
        expect(detail.get_by_text(re.compile(r"12\s600\s₽"))).to_be_visible()
    finally:
        clerk.goto("/settings")
        field = clerk.get_by_label("После ремонта")
        if field.input_value() != original_rate:
            field.fill(original_rate)
            clerk.get_by_role("button", name="Сохранить настройки").click()
            expect(clerk.get_by_text("Настройки сохранены.")).to_be_visible()

    draft = customer.request.post("/api/services/repair/analysis", headers=mutation,
                                  data={"text": "", "manual": True})
    assert draft.ok and draft.json()["mode"] == "manual"
    data = {"analysisId": draft.json()["id"], "customer": "Повтор запроса",
            "contact": "fixture@example.test", "values": {}}
    first = customer.request.post("/api/leads", headers=mutation, data=data)
    retry = customer.request.post("/api/leads", headers=mutation, data=data)
    assert first.status == 201 and retry.status == 200 and first.json() == retry.json()

    mobile = browser.new_page(base_url=base, viewport={"width": 375, "height": 812}, is_mobile=True, has_touch=True)
    mobile.goto("/request/cleaning?form=1")
    expect(mobile.get_by_role("heading", name="Уборка квартир")).to_be_visible()
    assert mobile.evaluate("document.documentElement.scrollWidth === window.innerWidth")
    capture(mobile, "customer-mobile.png")
    mobile.get_by_role("button", name="Заполнить вручную").click()
    expect(mobile.get_by_label("Площадь, м²")).to_be_visible()
    assert not errors, errors
    browser.close()

print("Passed: separate sessions, price and evidence, missing fields, settings and snapshot, access control, retry, mobile layout")
