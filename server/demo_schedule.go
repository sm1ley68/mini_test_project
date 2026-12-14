package main

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

const (
	demoOpeningHour     = 9
	demoClosingHour     = 19
	demoCapacityMinutes = 540
)

type demoCrew struct {
	id   int
	name string
	base string
}

var demoCrews = []demoCrew{
	{id: 1, name: "Бригада 1", base: "Северная база"},
	{id: 2, name: "Бригада 2", base: "Южная база"},
}

type demoStop struct {
	entry   agendaEntry
	address string
}

func demoWorkMinutes(work visitWork) int {
	area, ok := areaHundredths(work.Area)
	if work.Windows < 0 || work.Windows > 30 || work.OvenMinutes < 0 || work.OvenMinutes > 24000 || work.ExtraMinutes < 0 || work.ExtraMinutes > 240000 {
		return 0
	}
	if work.Repeat {
		minutes := work.Windows*20 + work.OvenMinutes + work.ExtraMinutes
		if minutes == 0 {
			return 0
		}
		return max(60, (minutes+14)/15*15)
	}
	if !ok {
		return 0
	}
	var setup int
	var perTenSquareMeters int64
	switch work.Kind {
	case "routine":
		setup, perTenSquareMeters = 30, 10
	case "deep":
		setup, perTenSquareMeters = 40, 18
	case "renovation":
		setup, perTenSquareMeters = 45, 24
	default:
		return 0
	}
	minutes := setup + int((area*perTenSquareMeters+999)/1000) + work.Windows*20 + work.OvenMinutes + work.ExtraMinutes
	return max(60, (minutes+14)/15*15)
}

func demoZone(address string) string {
	for _, zone := range []struct {
		name  string
		parts []string
	}{
		{"north", []string{"север", "химки", "митин", "лесная", "сокол"}},
		{"south", []string{"южн", "бутов", "чертанов", "царицын"}},
		{"center", []string{"центр", "тверск", "арбат", "садов"}},
	} {
		for _, part := range zone.parts {
			if strings.Contains(address, part) {
				return zone.name
			}
		}
	}
	return ""
}

func demoTravelMinutes(from, to string) int {
	from, to = strings.ToLower(strings.TrimSpace(from)), strings.ToLower(strings.TrimSpace(to))
	if from != "" && from == to {
		return 0
	}
	a, b := demoZone(from), demoZone(to)
	switch {
	case a == "" || b == "":
		return 45
	case a == b:
		return 20
	case a == "center" || b == "center":
		return 35
	default:
		return 60
	}
}

func demoShift(day time.Time) (time.Time, time.Time) {
	return time.Date(day.Year(), day.Month(), day.Day(), demoOpeningHour, 0, 0, 0, day.Location()),
		time.Date(day.Year(), day.Month(), day.Day(), demoClosingHour, 0, 0, 0, day.Location())
}

func demoLoad(day time.Time, crew demoCrew, stops []demoStop) crewLoad {
	load := crewLoad{Day: day.Format(time.DateOnly), Crew: crew.name, Visits: len(stops), CapacityMinutes: demoCapacityMinutes}
	from := crew.base
	for _, stop := range stops {
		slot := stop.entry.Slot
		load.WorkMinutes += int(slot.End.Sub(slot.Start).Minutes())
		load.TravelMinutes += demoTravelMinutes(from, stop.address)
		from = stop.address
	}
	load.TravelMinutes += demoTravelMinutes(from, crew.base)
	return load
}

type demoPlan struct {
	crew   demoCrew
	open   time.Time
	close  time.Time
	stops  []demoStop
	active int
}

func demoDayPlan(day time.Time, crew demoCrew, stops []demoStop) demoPlan {
	open, close := demoShift(day)
	load := demoLoad(day, crew, stops)
	return demoPlan{crew: crew, open: open, close: close, stops: stops, active: load.WorkMinutes + load.TravelMinutes}
}

func (plan demoPlan) projectedLoad(now, start time.Time, minutes int, address string) (int, bool) {
	if !start.After(now) || start.Before(plan.open) {
		return 0, false
	}
	index := sort.Search(len(plan.stops), func(i int) bool {
		return !plan.stops[i].entry.Slot.Start.Before(start)
	})
	from, to := plan.crew.base, plan.crew.base
	earliest, deadline := plan.open, plan.close
	if index > 0 {
		previous := plan.stops[index-1]
		from, earliest = previous.address, previous.entry.Slot.End
	}
	if index < len(plan.stops) {
		next := plan.stops[index]
		to, deadline = next.address, next.entry.Slot.Start
	}
	if now.After(earliest) {
		earliest = now
	}
	before, after := demoTravelMinutes(from, address), demoTravelMinutes(address, to)
	end := start.Add(time.Duration(minutes) * time.Minute)
	if start.Before(earliest.Add(time.Duration(before)*time.Minute)) ||
		end.Add(time.Duration(after)*time.Minute).After(deadline) {
		return 0, false
	}
	projected := plan.active + minutes + before + after - demoTravelMinutes(from, to)
	return projected, projected <= demoCapacityMinutes
}

func demoSlot(start time.Time, crew demoCrew, minutes int) visitSlot {
	return visitSlot{
		ID:    fmt.Sprintf("%s/%s/%d/%d", start.Format(time.DateOnly), start.Format("1504"), crew.id, minutes),
		Start: start, End: start.Add(time.Duration(minutes) * time.Minute), Crew: crew.name,
	}
}

func demoOffers(day, now time.Time, minutes int, address string, plans []demoPlan) []visitSlot {
	open, close := demoShift(day)
	var options []visitSlot
	for start := open; start.Before(close); start = start.Add(30 * time.Minute) {
		bestLoad := demoCapacityMinutes + 1
		var best demoCrew
		for _, plan := range plans {
			if load, fits := plan.projectedLoad(now, start, minutes, address); fits && load < bestLoad {
				best, bestLoad = plan.crew, load
			}
		}
		if best.id != 0 {
			options = append(options, demoSlot(start, best, minutes))
		}
	}
	return options
}
