package main

import (
	"testing"
	"time"
)

func TestDemoScheduleWorkDuration(t *testing.T) {
	tests := []struct {
		work visitWork
		want int
	}{
		{visitWork{Kind: "routine", Area: "70", Windows: 2}, 150},
		{visitWork{Kind: "renovation", Area: "70", Windows: 2}, 255},
		{visitWork{Kind: "renovation", Area: "70", Windows: 4}, 300},
	}
	for _, test := range tests {
		if got := demoWorkMinutes(test.work); got != test.want {
			t.Errorf("%+v: got %d minutes, want %d", test.work, got, test.want)
		}
	}
}

func demoTestStop(start time.Time, minutes int, crew demoCrew, address string) demoStop {
	return demoStop{entry: agendaEntry{Slot: demoSlot(start, crew, minutes)}, address: address}
}

func TestDemoScheduleChecksTravelBeforeAndAfter(t *testing.T) {
	day := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)
	now := day.Add(-time.Hour)
	north, south := "Лесная, 19", "Бутово, 10"
	crew := demoCrews[0]
	plan := demoDayPlan(day, crew, []demoStop{demoTestStop(day.Add(12*time.Hour), 120, crew, north)})
	for _, start := range []time.Time{day.Add(10 * time.Hour), day.Add(14*time.Hour + 30*time.Minute)} {
		if _, ok := plan.projectedLoad(now, start, 90, south); ok {
			t.Errorf("accepted a route without time for a cross-city trip at %s", start)
		}
		if _, ok := plan.projectedLoad(now, start, 90, north); !ok {
			t.Errorf("rejected a visit at the same address at %s", start)
		}
	}
}

func TestDemoScheduleLimitsLoadAndChoosesLessBusyCrew(t *testing.T) {
	day := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)
	now := day.Add(-time.Hour)
	first, second := demoCrews[0], demoCrews[1]
	stop := demoTestStop(day.Add(9*time.Hour), 390, first, first.base)
	busy := demoDayPlan(day, first, []demoStop{stop})
	free := demoDayPlan(day, second, nil)
	if _, ok := busy.projectedLoad(now, day.Add(16*time.Hour), 165, first.base); ok {
		t.Fatal("accepted a visit that fits in the shift but exceeds daily active capacity")
	}
	wantStart := day.Add(16*time.Hour + 30*time.Minute)
	for _, slot := range demoOffers(day, now, 60, "Тверская, 1", []demoPlan{busy, free}) {
		if slot.Start.Equal(wantStart) {
			if slot.Crew != second.name {
				t.Fatalf("want less busy crew, got %s", slot.Crew)
			}
			return
		}
	}
	t.Fatal("both crews had room at the tested start time")
}
