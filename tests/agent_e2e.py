"""Verify the customer conversation and manager queue against a disposable database."""

import os
from datetime import date, timedelta
from uuid import uuid4

from playwright.sync_api import expect, sync_playwright


BASE = os.environ.get("TEST_BASE_URL", "http://127.0.0.1:8766")
PASSWORD = os.environ.get("TEST_MANAGER_PASSWORD", "vhodjashie-demo")
REQUEST = "Нужна уборка после ремонта, 70 м² и четыре окна. Бюджет 15 тысяч."


def start(page, service, text):
    page.goto(f"/request/{service}")
    page.get_by_label("Ваш запрос").fill(text)
    page.get_by_role("button", name="Отправить помощнику").click()


def answer(page, label, value):
    page.get_by_label(label).fill(value)
    page.get_by_role("button", name="Ответить").click()


def identify(page, name):
    page.get_by_label("Как к вам обращаться").fill(name)
    page.get_by_label("Телефон или почта").fill("demo@example.test")
    page.get_by_role("button", name="Продолжить").click()


with sync_playwright() as driver:
    browser = driver.chromium.launch(channel=os.environ.get("TEST_BROWSER_CHANNEL"))
    staff = browser.new_context(base_url=BASE)
    customer = browser.new_context(base_url=BASE, viewport={"width": 375, "height": 850})
    clerk = staff.new_page()
    page = customer.new_page()
    today = date.fromisoformat(customer.request.get("/api/services").json()["today"])
    visit = (today + timedelta(days=2)).isoformat()
    label = uuid4().hex[:8]
    ready_name, review_name, repair_name = (f"{name} {label}" for name in ("Агент", "Бюджет", "Ремонт"))

    page.goto("/request/cleaning")
    page.get_by_role("button", name="Подставить пример").click()
    page.get_by_role("button", name="Отправить помощнику").click()
    missing = page.get_by_role("heading", name="Какая уборка нужна?")
    count = page.get_by_role("heading", name="Сколько окон нужно помыть?")
    expect(missing.or_(count)).to_be_visible()
    if missing.is_visible():
        page.get_by_role("button", name="После ремонта").click()
    answer(page, "Количество окон", "4")
    page.get_by_role("button", name="Часть можно отложить").click()
    expect(page.get_by_label("Желаемая дата визита")).to_be_visible()
    page.reload()
    answer(page, "Желаемая дата визита", visit)
    answer(page, "Адрес уборки", "Лесная, 19")
    identify(page, ready_name)
    expect(page.get_by_text("Вариант в бюджете", exact=False)).to_contain_text("14 300")
    expect(page.get_by_role("button", name="Подтвердить смету")).to_be_in_viewport(ratio=1)
    page.get_by_label("Напомнить про оставшиеся окна").check()
    page.get_by_label("Дата напоминания").fill(today.isoformat())
    page.get_by_role("button", name="Подтвердить смету").click()
    expect(page.get_by_role("heading", name="Смета согласована.", exact=True)).to_be_visible()
    expect(page.get_by_text("14 300 ₽", exact=True)).to_be_visible()
    expect(page.get_by_role("link", name="Открыть смету", exact=True)).to_be_in_viewport(ratio=1)
    page.reload()
    expect(page.get_by_text("14 300 ₽", exact=True)).to_be_visible()
    page.get_by_role("link", name="Открыть смету", exact=True).click()
    expect(page.get_by_role("heading", name="Смета подтверждена")).to_be_visible()
    expect(page.get_by_text("14 300 ₽", exact=True)).to_be_visible()
    page.go_back()
    assert page.evaluate("document.documentElement.scrollWidth <= window.innerWidth")

    page.get_by_role("button", name="Новая заявка").click()
    start(page, "cleaning", REQUEST)
    page.get_by_role("button", name="Изменить запрос").click()
    page.get_by_label("Обновлённый запрос").fill(f"{REQUEST} Все четыре окна обязательны.")
    page.get_by_role("button", name="Пересчитать по новому запросу").click()
    identify(page, review_name)
    expect(page.get_by_role("heading", name="Обязательный состав стоит", exact=False)).to_contain_text("16 000 ₽")
    page.get_by_role("button", name="Передать менеджеру").click()
    expect(page.get_by_role("heading", name="Заявка передана менеджеру.", exact=False)).to_be_visible()

    start(page, "repair", "Нужно починить телевизор.")
    answer(page, "Марка и модель", "Samsung UE43")
    answer(page, "Что случилось с устройством", "Не включается после отключения света.")
    identify(page, repair_name)
    expect(page.get_by_role("heading", name="Стоимость ремонта мастер определит", exact=False)).to_be_visible()
    page.get_by_role("button", name="Передать менеджеру").click()
    expect(page.get_by_role("heading", name="Заявка передана менеджеру.", exact=False)).to_be_visible()

    clerk.goto("/manager")
    clerk.get_by_label("Пароль").fill(PASSWORD)
    clerk.get_by_role("button", name="Войти").click()
    expect(clerk.get_by_role("heading", name="Очередь заявок")).to_be_visible()
    for customer_name in (ready_name, review_name, repair_name):
        expect(clerk.get_by_role("button", name=customer_name, exact=False)).to_be_visible()
    response = staff.request.get("/api/manager/leads")
    assert response.ok, response.status
    leads = {lead["customer"]: lead for lead in response.json()}
    ready = leads[ready_name]
    assert ready["autoConfirmed"]
    assert ready["order"]["confirmations"][0]["estimate"]["total"] == 1_430_000
    assert ready["order"]["assignment"]["windows"] == 2
    assert ready["order"]["deferred"] == {"windows": 2, "reminder": today.isoformat()}
    review = leads[review_name]
    assert "16 000 ₽, бюджет — 15 000 ₽" in review["managerReason"]
    assert "offer" not in review["order"]
    assert "после диагностики" in leads[repair_name]["managerReason"]

    budget_label = "Нужно согласовать бюджет"
    budget_row = clerk.get_by_role("button", name=review_name, exact=False)
    expect(budget_row).to_contain_text(budget_label)
    budget_row.click()
    desk = clerk.get_by_role("complementary", name="Панель заказа")
    expect(desk.get_by_text(budget_label, exact=True)).to_be_visible()
    expect(desk.get_by_role("button", name="Скопировать вопросы")).to_have_count(0)
    desk.get_by_role("button", name="Открыть расчёт").click()
    expect(clerk.get_by_role("heading", name="Состав предложения")).to_be_focused()

    mobile_staff = browser.new_context(base_url=BASE, viewport={"width": 375, "height": 812}, storage_state=staff.storage_state())
    mobile_desk = mobile_staff.new_page()
    mobile_desk.goto(f"/manager?lead={review['id']}")
    expect(mobile_desk.get_by_role("heading", name=review_name)).to_be_visible()
    expect(mobile_desk.get_by_role("button", name="Открыть расчёт")).to_be_in_viewport(ratio=1)
    expect(mobile_desk.get_by_role("region", name="Список заявок")).to_be_hidden()
    mobile_desk.get_by_role("button", name="К очереди", exact=False).click()
    mobile_row = mobile_desk.get_by_role("button", name=review_name, exact=False)
    expect(mobile_row).to_be_visible()
    mobile_row.click()
    expect(mobile_desk.get_by_role("button", name="Открыть расчёт")).to_be_in_viewport(ratio=1)
    mobile_desk.go_back()
    expect(mobile_row).to_be_visible()
    print("Agent dialog, mobile layout, resume, quote, deferred work, handoff and manager queue: OK")
