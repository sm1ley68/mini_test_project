"""Verify the CRM tool flow, booking conflicts, and the staff calendar."""

import json
import os
from concurrent.futures import ThreadPoolExecutor
from datetime import date, timedelta
from urllib.error import HTTPError
from urllib.request import Request, urlopen
from uuid import uuid4

from playwright.sync_api import expect, sync_playwright


BASE = os.environ.get("TEST_BASE_URL", "http://127.0.0.1:8766")
PASSWORD = os.environ.get("TEST_MANAGER_PASSWORD", "vhodjashie-demo")
HEADERS = {"X-Intake-Request": "1", "Content-Type": "application/json"}
SUFFIX = uuid4().hex[:8]


def request(path, data=None):
    body = json.dumps(data).encode() if data is not None else None
    try:
        with urlopen(Request(BASE + path, data=body, headers=HEADERS), timeout=20) as response:
            return response.status, json.load(response)
    except HTTPError as error:
        return error.code, json.load(error)


def ok(path, data=None):
    status, payload = request(path, data)
    assert 200 <= status < 300, (status, payload)
    return payload


def agreed(name, day, address="Тестовая улица, 19", work="Уборка после ремонта, квартира 70 м², два окна."):
    draft = ok("/api/agent/chats", {
        "serviceId": "cleaning", "text": work,
    })
    path = f"/api/agent/chats/{draft['id']}/turn"
    answers = {
        "date": {"value": day},
        "address": {"value": address},
        "contact": {"name": name, "contact": "booking@example.test"},
    }
    for wanted in ("date", "address", "contact"):
        assert draft["prompt"]["step"] == wanted, draft["prompt"]
        draft = ok(path, {"version": draft["version"], "action": "answer", **answers[wanted]})
    assert draft["prompt"]["step"] == "confirm"
    return ok(path, {"version": draft["version"], "action": "confirm"})


def visit_api(chat):
    return f"/api/estimates/{chat['estimateToken']}/visit"


today = date.fromisoformat(ok("/api/services")["today"])
day = (today + timedelta(days=2)).isoformat()
first = agreed(f"Бронирование {SUFFIX}", day)

with sync_playwright() as driver:
    browser = driver.chromium.launch(channel=os.environ.get("TEST_BROWSER_CHANNEL"))
    customer = browser.new_context(base_url=BASE, viewport={"width": 375, "height": 850})
    page = customer.new_page()
    page.add_init_script(
        "sessionStorage.setItem('vhodjashie:active-chat:cleaning', " + json.dumps(first["id"]) + ");"
    )
    page.goto("/request/cleaning")
    expect(page.get_by_role("heading", name="Выберите время выезда")).to_be_visible()
    expect(page.get_by_text("4 ч 15 мин", exact=True)).to_be_visible()
    booking_button = page.get_by_role("button", name="Забронировать выезд")
    expect(booking_button).to_be_in_viewport(ratio=1)
    expect(booking_button).to_be_disabled()
    page.get_by_role("radio").first.check()
    expect(booking_button).to_be_in_viewport(ratio=1)
    booking_button.click()
    expect(page.get_by_role("heading", name="Выезд забронирован")).to_be_visible()
    assert page.evaluate("document.documentElement.scrollWidth <= window.innerWidth")
    page.reload()
    expect(page.get_by_role("heading", name="Выезд забронирован")).to_be_visible()

    booked = ok(visit_api(first))["booking"]
    far_day = (today + timedelta(days=9)).isoformat()
    short = agreed(f"Поддерживающая {SUFFIX}", far_day, "Лесная, 19", "Нужна поддерживающая уборка, квартира 70 м².")
    assert ok(visit_api(short))["durationMinutes"] == 105
    cross = agreed(f"Другой район {SUFFIX}", far_day, "Арбат, 19", "Нужна поддерживающая уборка, квартира 70 м².")
    assert ok(visit_api(short))["slots"][0]["start"] < ok(visit_api(cross))["slots"][0]["start"]
    second = agreed(f"Первый на смену {SUFFIX}", day)
    third = agreed(f"Второй на смену {SUFFIX}", day)
    options = ok(visit_api(second))["slots"]
    assert booked["slot"]["id"] not in [slot["id"] for slot in options]
    start = options[0]
    overlap = next(slot for slot in options
                   if slot["crew"] == start["crew"] and start["start"] < slot["start"] < start["end"])
    with ThreadPoolExecutor(max_workers=2) as pool:
        attempts = list(pool.map(lambda pair: request(visit_api(pair[0]), {"slotId": pair[1]["id"]}),
                                 [(second, start), (third, overlap)]))
    assert sorted(status for status, _ in attempts) == [200, 409], attempts
    winner = second if attempts[0][0] == 200 else third
    duplicate = ok(visit_api(winner), {"slotId": options[1]["id"]})
    assert duplicate == next(payload for status, payload in attempts if status == 200)

    assert request("/api/manager/schedule")[0] == 401
    staff = browser.new_context(base_url=BASE, viewport={"width": 1440, "height": 900})
    clerk = staff.new_page()
    clerk.goto("/schedule")
    clerk.get_by_label("Пароль").fill(PASSWORD)
    clerk.get_by_role("button", name="Войти").click()
    expect(clerk.get_by_role("heading", name="Расписание выездов")).to_be_visible()
    expect(clerk.get_by_role("meter").first).to_be_visible()
    agenda = staff.request.get("/api/manager/schedule").json()
    assert any(load["workMinutes"] >= 255 and load["travelMinutes"] > 0 for load in agenda["loads"])
    clerk.get_by_role("link", name=f"Заявка № {first['number']:03d}", exact=True).click()
    expect(clerk.get_by_text("Выезд забронирован", exact=True)).to_be_visible()
    print("MCP calculated duration, crew loads, overlapping bookings and idempotent retry: OK")
