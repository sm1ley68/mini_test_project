"""Verify booking revisions, safe rescheduling, reminders and repeat visits."""

import os
from datetime import date, timedelta

from playwright.sync_api import expect, sync_playwright


BASE = os.environ.get("TEST_BASE_URL", "http://127.0.0.1:8766")
HEADERS = {"X-Intake-Request": "1"}


def get(context, path):
    response = context.request.get(path)
    assert response.ok, response.text()
    return response.json()


def post(context, path, status=200, **body):
    response = context.request.post(path, headers=HEADERS, data=body)
    assert response.status == status, (path, response.status, response.text())
    return response.json()


def agree(context, today, area=70, reminder=False):
    request = f"Уборка после ремонта, {area} м²"
    if reminder:
        request += " и четыре окна. Бюджет 15 тысяч."
    chat = post(context, "/api/agent/chats", status=201, serviceId="cleaning", text=request)
    path = f"/api/agent/chats/{chat['id']}/turn"
    preferred = (date.fromisoformat(today) + timedelta(days=2)).isoformat()
    answers = {
        "window_choice": {"value": "defer"}, "date": {"value": preferred}, "address": {"value": "Лесная, 19"},
        "contact": {"name": f"Выезд {area}", "contact": "visit@example.test"},
    }
    while chat["prompt"]["step"] != "confirm":
        chat = post(context, path, version=chat["version"], action="answer", **answers.pop(chat["prompt"]["step"]))
    return post(context, path, version=chat["version"], action="confirm", reminder=today if reminder else "")


with sync_playwright() as driver:
    browser = driver.chromium.launch(channel=os.environ.get("TEST_BROWSER_CHANNEL"))
    customer = browser.new_context(base_url=BASE, viewport={"width": 390, "height": 844})
    staff = browser.new_context(base_url=BASE)
    post(staff, "/api/session", password=os.environ.get("TEST_MANAGER_PASSWORD", "vhodjashie-demo"))
    today = get(customer, "/api/services")["today"]
    chat = agree(customer, today, reminder=True)
    order = f"/api/manager/leads/{chat['id']}"
    estimate = f"/api/estimates/{chat['estimateToken']}"
    visit = estimate + "/visit"
    assert get(staff, order)["visitState"]["status"] == "awaiting"
    old_slot = get(customer, visit)["slots"][0]
    old = post(customer, visit, slotId=old_slot["id"])
    assert old["revision"] == 1
    assert get(staff, order)["visitState"]["status"] == "booked"

    before = get(staff, order)
    changed = post(staff, order + "/order", action="publish_estimate", version=before["version"], choice="fit",
                   intent={"budget": 1_515_000, "windows": 4, "requiredWindows": 2})
    new_token = changed["order"]["offer"]["token"]
    estimate = f"/api/estimates/{new_token}"
    visit = estimate + "/visit"
    post(customer, estimate + "/confirmation", reminder=today)
    checked = get(customer, visit)
    assert checked["recheck"] and checked["booking"]["id"] == old["id"], checked
    assert get(staff, order)["visitState"]["status"] == "attention"
    post(customer, visit, status=409, action="move", slotId="not-a-slot", bookingId=old["id"])
    assert get(customer, visit)["booking"]["id"] == old["id"]

    client_page = customer.new_page()
    client_page.goto(f"/estimate/{new_token}")
    expect(client_page.get_by_role("heading", name="Предыдущее время выезда")).to_be_visible()
    client_page.get_by_role("radio").first.check()
    client_page.get_by_role("button", name="Подтвердить новое время").click()
    expect(client_page.get_by_role("heading", name="Выезд забронирован")).to_be_visible()
    moved = get(customer, visit)["booking"]
    assert moved["revision"] == 2 and moved["id"] != old["id"]
    post(customer, visit, status=409, action="cancel", bookingId=old["id"])
    assert get(customer, visit)["booking"]["id"] == moved["id"]

    reminders = get(staff, "/api/manager/reminders")
    assert [row["id"] for row in reminders] == [chat["id"]]
    owner = staff.new_page()
    owner.goto("/manager")
    owner.get_by_text("Напоминания об отложенных работах", exact=False).first.click()
    owner.get_by_role("link", name="Выезд 70", exact=False).click()
    deferred = owner.locator("#deferred-work")
    deferred.get_by_role("button", name="Подготовить повторное предложение").click()
    deferred.get_by_role("radio").first.check()
    deferred.get_by_role("button", name="Забронировать выезд").click()
    expect(deferred.get_by_role("heading", name="Выезд забронирован")).to_be_visible()
    saved = get(staff, order)
    repeat = saved["order"]["bookings"][0]
    assert repeat["orderId"] != chat["id"] and repeat["windows"] == 1
    assert repeat["total"] == 85_000 and repeat["visit"]["slot"]["start"] >= moved["slot"]["end"]
    assert get(staff, "/api/manager/reminders") == []
    day = repeat["day"]
    schedule = get(staff, f"/api/manager/schedule?from={day}")
    assert any(entry.get("repeat") and entry["orderId"] == chat["id"] for entry in schedule["entries"])

    blocked = staff.request.patch(order, headers=HEADERS, data={"action": "close", "version": saved["version"]})
    assert blocked.status == 409
    deferred.get_by_role("button", name="Отменить выезд").click()
    deferred.get_by_role("button", name="Подтвердить отмену").click()
    expect(deferred.get_by_text("Выезд отменён.", exact=False)).to_be_visible()
    assert get(staff, "/api/manager/reminders")[0]["id"] == chat["id"]
    client_page.get_by_role("button", name="Отменить выезд").click()
    client_page.get_by_role("button", name="Подтвердить отмену").click()
    expect(client_page.get_by_text("Выезд отменён.", exact=False)).to_be_visible()
    assert get(staff, order)["visitState"]["status"] == "awaiting"
    schedule = get(staff, f"/api/manager/schedule?from={day}")
    assert not any(entry.get("orderId") == chat["id"] for entry in schedule["entries"])

    unsupported = agree(customer, today, area=900)
    assert get(customer, f"/api/estimates/{unsupported['estimateToken']}/visit")["unsupported"]
    assert get(staff, f"/api/manager/leads/{unsupported['id']}")["visitState"]["status"] == "attention"
    print("Booking revision, reschedule, cancellation, manager recovery and repeat CRM visit: OK")
