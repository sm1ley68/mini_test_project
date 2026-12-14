"""Verify the bundled demo with Python's standard library and no browser or API key."""

import argparse
import json
from datetime import date, timedelta
from urllib.error import HTTPError, URLError
from urllib.request import Request, urlopen


def verify(base):
    def request(path, data=None, method=None, status=200):
        body = json.dumps(data).encode() if data is not None else None
        req = Request(base + "/api" + path, data=body, method=method, headers={
            "X-Intake-Request": "1",
            "Content-Type": "application/json",
        })
        try:
            with urlopen(req, timeout=15) as result:
                code, payload = result.status, json.load(result)
        except HTTPError as error:
            code, payload = error.code, error.read().decode()
        assert code == status, f"{method or ('POST' if data else 'GET')} {path}: {code}, {payload}"
        return payload

    assert request("/health")["ok"]
    session = request("/session")
    assert session["authenticated"] and session["demoAccess"], "Start the bundled passwordless demo."
    today = request("/services")["today"]
    preferred = (date.fromisoformat(today) + timedelta(days=2)).isoformat()
    text = "Нужна уборка после ремонта, квартира 70 м², четыре окна. Бюджет 15 тысяч."

    def start(message):
        return request("/agent/chats", {"serviceId": "cleaning", "text": message}, status=201)

    def turn(chat, action, **data):
        return request(f"/agent/chats/{chat['id']}/turn", {"version": chat["version"], "action": action, **data})

    def lead(chat):
        return request(f"/manager/leads/{chat['id']}")

    def close(chat):
        current = lead(chat)
        request(f"/manager/leads/{chat['id']}", {"version": current["version"], "action": "close"}, method="PATCH")

    order = start(text)
    if order["prompt"]["step"] == "kind":
        order = turn(order, "answer", value="renovation")
    assert order["prompt"]["step"] == "window_choice", order["prompt"]
    order = turn(order, "answer", value="defer")
    answers = {
        "date": {"value": preferred},
        "address": {"value": "Лесная, 19"},
        "contact": {"name": "Проверка демо", "contact": "review@example.test"},
    }
    for step in ("date", "address", "contact"):
        assert order["prompt"]["step"] == step, order["prompt"]
        order = turn(order, "answer", **answers[step])
    prompt = order["prompt"]
    assert prompt["step"] == "confirm" and prompt["estimate"]["total"] == 1_430_000, prompt
    assert prompt["fullTotal"] == 1_600_000 and prompt["remaining"] == 2, prompt
    order = turn(order, "confirm", reminder=today)
    visit_url = f"/estimates/{order['estimateToken']}/visit"
    slots = request(visit_url)["slots"]
    booking = request(visit_url, {"slotId": slots[0]["id"]})
    try:
        current = lead(order)
        assert current["autoConfirmed"] and current["visitState"]["status"] == "booked"
        assert booking["revision"] == current["order"]["confirmations"][0]["revision"]
        assert current["order"]["assignment"]["windows"] == 2
        assert any(row["id"] == order["id"] for row in request("/manager/reminders"))
        start_day = booking["slot"]["start"][:10]
        agenda = request(f"/manager/schedule?from={start_day}")
        assert any(entry.get("orderId") == order["id"] for entry in agenda["entries"])
        print("14 300 ₽ вместо 16 000 ₽, два окна отложены, выезд записан и появился в CRM.")
    finally:
        request(visit_url, {"action": "cancel", "bookingId": booking["id"]})
        close(order)

    conflict = start(text + " Все четыре окна обязательны.")
    if conflict["prompt"]["step"] == "kind":
        conflict = turn(conflict, "answer", value="renovation")
    assert conflict["prompt"]["step"] == "contact", conflict["prompt"]
    conflict = turn(conflict, "answer", **answers["contact"])
    assert conflict["prompt"]["step"] == "handoff", conflict["prompt"]
    conflict = turn(conflict, "handoff")
    try:
        current = lead(conflict)
        assert "бюджет" in current["managerReason"].lower()
        assert current["orderPlan"]["fit"] is None and not current["order"].get("offer")
        print("Обязательный состав за 16 000 ₽ при бюджете 15 000 ₽ передан менеджеру с причиной.")
    finally:
        close(conflict)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--url", default="http://127.0.0.1:8766")
    args = parser.parse_args()
    try:
        verify(args.url.rstrip("/"))
    except (AssertionError, KeyError, URLError) as error:
        parser.exit(1, f"Демо-проверка завершилась ошибкой: {error}\n")
